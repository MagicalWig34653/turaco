package wiring

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/httpx"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/setup"
)

// The setup page as cmd/turaco-api wires it: real token store, grant operation and throttle table.
func TestSetupPageCreatesFirstAdministratorWithDatabaseThrottle(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	// An own documentation address, so no other test shares this client's counters.
	const client = "198.51.100.77"
	granter := NewFirstAdministrator(pool)
	if exists, err := granter.AdministratorExists(ctx); err != nil || exists {
		t.Fatalf("precondition: no administrator in the test database: exists=%v, %v", exists, err)
	}

	var userID string
	if err := pool.QueryRow(ctx, `INSERT INTO organization.users(display_name, primary_email)
		VALUES ('Setup Example', 'setup-' || uuidv7()::text || '@example.test') RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, q := range []string{
			`DELETE FROM platform.audit_events WHERE metadata->>'userId' = $1 OR target_id IN (SELECT id::text FROM platform.role_assignments WHERE subject_id = $1::uuid)`,
			`DELETE FROM platform.role_assignments WHERE subject_id = $1::uuid`,
			`DELETE FROM organization.users WHERE id = $1::uuid`,
		} {
			if _, err := pool.Exec(ctx, q, userID); err != nil {
				t.Errorf("cleanup: %v", err)
			}
		}
	})
	clean := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM platform.auth_throttle WHERE key LIKE '%' || $1 || '%'`, client); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	}
	clean()
	t.Cleanup(clean)

	store := setup.NewStore(pool)
	token, _, err := store.Issue(ctx, audit.SystemActor("setup-test"), "setup-page-test", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	throttle := authentication.NewThrottle(pool, authentication.ThrottleConfig{}, nil)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	(&setup.Handler{Store: store, Granter: granter, Limiter: throttle, Logger: logger}).Register(mux)
	server := httpx.Middleware(logger, mux) // assigns the request id the audit entries need
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/setup/first-administrator", strings.NewReader(body))
		r.RemoteAddr = client + ":1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+r.Host)
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}

	if w := post(`{"token":"` + token + `","user":"` + userID + `"}`); w.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if exists, err := granter.AdministratorExists(ctx); err != nil || !exists {
		t.Fatalf("no administrator after setup: %v, %v", exists, err)
	}

	// Ten attempts per window and client address; one is used up.
	for i := 2; i <= 10; i++ {
		if w := post(`{"token":"x","user":"a"}`); w.Code != http.StatusForbidden {
			t.Fatalf("attempt %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w := post(`{"token":"x","user":"a"}`); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d %s", w.Code, w.Body)
	}

	// Setup attempts have their own counter and must not lock the sign-in of the same address.
	if ok, _, err := throttle.ReserveClient(ctx, authentication.ClientKey(client)); err != nil || !ok {
		t.Fatalf("sign-in attempt after setup attempts: %v %v", ok, err)
	}
}
