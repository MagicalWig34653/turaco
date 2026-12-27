package events_test

import (
	"context"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/events"
)

func TestPurgeProcessedKeepsEverythingUnprocessed(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	const correlation = "purge-processed-test"
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM platform.outbox_events WHERE correlation_id = $1`, correlation); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	rows := []struct {
		name, status string
		processedAge *int // days; nil: no processed_at
		kept         bool
	}{
		{"old processed", "processed", ptr(100), false},
		{"old processed 2", "processed", ptr(91), false},
		{"recent processed", "processed", ptr(89), true},
		{"old pending", "pending", nil, true},
		{"old processing", "processing", nil, true},
		{"old failed", "failed", nil, true},
		{"old pending with processed_at", "pending", ptr(400), true},
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		if err := pool.QueryRow(ctx, `
			INSERT INTO platform.outbox_events(event_type, event_version, occurred_at, correlation_id, payload, status, available_at, processed_at)
			VALUES ('test.purge', 1, now() - interval '500 days', $1, '{}', $2, now() + interval '1 day',
			        CASE WHEN $3::int IS NULL THEN NULL ELSE now() - make_interval(days => $3::int) END)
			RETURNING id::text`, correlation, r.status, r.processedAge).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}

	// A batch of 1 also proves that the purge works through more than one batch.
	deleted, err := events.PurgeProcessed(ctx, pool, 90, 1)
	if err != nil {
		t.Fatal(err)
	}
	if deleted < 2 {
		t.Errorf("deleted = %d, want at least 2", deleted)
	}
	for i, r := range rows {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.outbox_events WHERE id = $1)`, ids[i]).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != r.kept {
			t.Errorf("%s: exists = %v, want %v", r.name, exists, r.kept)
		}
	}
}

func TestPurgeProcessedDisabledDeletesNothing(t *testing.T) {
	pool := dbtest.Pool(t)
	deleted, err := events.PurgeProcessed(context.Background(), pool, 0, 100)
	if err != nil || deleted != 0 {
		t.Fatalf("deleted = %d, err = %v, want 0, nil", deleted, err)
	}
}

func ptr(n int) *int { return &n }
