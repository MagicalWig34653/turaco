package notifications_test

import (
	"context"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/notifications"
)

func TestPurgeReadKeepsUnreadAndUndelivered(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	const recipient = "0190a000-0000-7000-8000-0000000087ac"
	cleanup := func() {
		if _, err := pool.Exec(ctx, `DELETE FROM platform.notifications WHERE recipient_user_id = $1`, recipient); err != nil {
			t.Fatal(err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	rows := []struct {
		name     string
		readAge  *int // days; nil: unread
		delivery string
		kept     bool
	}{
		{"old read", days(100), "", false},
		{"old read and delivered", days(91), "delivered", false},
		{"old read, delivery failed", days(100), "failed", false},
		{"old read, delivery cancelled", days(100), "cancelled", false},
		{"recently read", days(89), "", true},
		{"old unread", nil, "", true},
		{"old read, delivery pending", days(100), "pending", true},
		{"old read, delivery sending", days(100), "sending", true},
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		if err := pool.QueryRow(ctx, `
			INSERT INTO platform.notifications(recipient_user_id, category, dedupe_key, created_at, read_at)
			VALUES ($1, 'test.purge', $2, now() - interval '500 days',
			        CASE WHEN $3::int IS NULL THEN NULL ELSE now() - make_interval(days => $3::int) END)
			RETURNING id::text`, recipient, r.name, r.readAge).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
		if r.delivery == "" {
			continue
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO platform.notification_deliveries(notification_id, channel, status, delivered_at)
			VALUES ($1, 'email', $2, CASE WHEN $2 = 'delivered' THEN now() END)`, ids[i], r.delivery); err != nil {
			t.Fatal(err)
		}
	}

	deleted, err := notifications.PurgeRead(ctx, pool, 90, 1)
	if err != nil {
		t.Fatal(err)
	}
	if deleted < 4 {
		t.Errorf("deleted = %d, want at least 4", deleted)
	}
	for i, r := range rows {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.notifications WHERE id = $1)`, ids[i]).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != r.kept {
			t.Errorf("%s: exists = %v, want %v", r.name, exists, r.kept)
		}
	}
}

func TestPurgeReadDisabledDeletesNothing(t *testing.T) {
	pool := dbtest.Pool(t)
	deleted, err := notifications.PurgeRead(context.Background(), pool, 0, 100)
	if err != nil || deleted != 0 {
		t.Fatalf("deleted = %d, err = %v, want 0, nil", deleted, err)
	}
}

func days(n int) *int { return &n }
