package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/modules"
)

// The API builds the AI service with the module switches (cmd/turaco-api). That path must pass the registry
// self-check, and the write tool must still prepare and execute, and be "not found" while its module is off.
func TestAIStartsWithModuleSwitchesAndPreparesAndExecutesTheWriteTool(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	reset := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM platform.module_switches`) }
	reset()
	t.Cleanup(reset)
	mods := modules.NewService(pool, modules.Options{CacheTTL: time.Millisecond})

	svc, err := AI(pool, AIConfig{Enabled: true, TenantID: "t", Modules: mods})
	if err != nil {
		t.Fatalf("AI startup: %v", err)
	}
	var tool ai.Tool
	for _, tl := range svc.Registry().Tools() {
		if tl.Name == "tickets.draft_internal_note" {
			tool = tl
		}
	}
	if tool.Write == nil || tool.Handler != nil {
		t.Fatalf("write tool: %+v", tool)
	}

	var agent, corr, ticket string
	if err := pool.QueryRow(ctx, `INSERT INTO organization.users(display_name, primary_email)
		VALUES ('Erika Example', 'ai-startup-' || uuidv7()::text || '@example.test') RETURNING id::text, 'ai-startup-' || uuidv7()::text`).Scan(&agent, &corr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM platform.audit_events WHERE correlation_id = $1`, corr)
		_, _ = pool.Exec(ctx, `DELETE FROM platform.outbox_events WHERE correlation_id = $1`, corr)
		_, _ = pool.Exec(ctx, `DELETE FROM servicedesk.tickets WHERE reporter_user_id = $1::uuid`, agent)
		_, _ = pool.Exec(ctx, `DELETE FROM organization.users WHERE id = $1::uuid`, agent)
	})
	if err := pool.QueryRow(ctx, `INSERT INTO servicedesk.tickets(title, description, reporter_user_id, affected_user_id)
		VALUES ('VPN drops', 'Every hour', $1::uuid, $1::uuid) RETURNING id::text`, agent).Scan(&ticket); err != nil {
		t.Fatal(err)
	}
	caller := ai.Caller{UserID: agent, TenantID: "t", CorrelationID: corr,
		Permissions: map[string]struct{}{"tickets.view": {}, "tickets.manage": {}}}
	input := json.RawMessage(`{"ticketId":"` + ticket + `","body":"Checked the tunnel logs."}`)

	prep, err := tool.Write.Prepare(ctx, caller, input)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	x := ai.Execution{IdempotencyKey: agent, TargetVersion: prep.TargetVersion}
	if _, err := tool.Write.Execute(ctx, caller, input, x); err != nil {
		t.Fatalf("execute: %v", err)
	}
	var notes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM servicedesk.ticket_comments WHERE ticket_id = $1::uuid AND internal`, ticket).Scan(&notes); err != nil || notes != 1 {
		t.Fatalf("internal notes = %d, %v", notes, err)
	}

	zero := 0
	admin := modules.Caller{UserID: agent, CorrelationID: corr, CanManage: true}
	// Dependents first; the module of the write tool last.
	for _, key := range []string{"planning", "security", "remoteaccess", "endpoints", "knowledge", "servicedesk"} {
		if _, err := mods.Disable(ctx, admin, key, "not_needed", &zero); err != nil {
			t.Fatalf("disable %s: %v", key, err)
		}
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := tool.Write.Prepare(ctx, caller, input); !errors.Is(err, ai.ErrToolNotFound) {
		t.Errorf("prepare with the module off: %v", err)
	}
	if _, err := tool.Write.Execute(ctx, caller, input, x); !errors.Is(err, ai.ErrToolNotFound) {
		t.Errorf("execute with the module off: %v", err)
	}
}
