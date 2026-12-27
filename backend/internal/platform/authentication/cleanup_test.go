package authentication

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

func runCleanup(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if err := NewCleanupHandler(pool)(context.Background(), jobs.Job{}); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupDeletesExpiredAndRevokedSessionsOnly(t *testing.T) {
	_, _, pool := newTestThrottle(t)
	ctx := context.Background()
	method := "zt-cleanup-" + randHex(6)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM platform.sessions WHERE auth_method LIKE $1`, method+"%")
	})
	insert := func(name, idle, absolute, revoked string) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO platform.sessions (token_hash, user_id, auth_method, idle_expires_at, absolute_expires_at, revoked_at)
			VALUES (sha256(convert_to($1::text, 'UTF8')), uuidv7(), $1,
			        now() + $2::interval, now() + $3::interval, now() + nullif($4, '')::interval)`,
			method+"-"+name, idle, absolute, revoked)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("valid", "30 minutes", "8 hours", "")
	insert("expired", "-2 hours", "-1 minute", "")
	insert("revoked", "30 minutes", "8 hours", "-1 minute")

	runCleanup(t, pool)

	var left []string
	if err := pool.QueryRow(ctx, `SELECT coalesce(array_agg(auth_method ORDER BY auth_method), '{}') FROM platform.sessions WHERE auth_method LIKE $1`, method+"%").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0] != method+"-valid" {
		t.Fatalf("sessions left: %v, want only the valid one", left)
	}
}

func TestCleanupDeletesIdleThrottleRowsAndKeepsRunningLocks(t *testing.T) {
	_, _, pool := newTestThrottle(t)
	ctx := context.Background()
	stale := throttleKey(t, pool, "id:")
	staleExpiredLock := throttleKey(t, pool, "id:")
	staleRunningLock := throttleKey(t, pool, "id:")
	fresh := throttleKey(t, pool, "id:")
	for _, r := range []struct {
		key    string
		age    time.Duration
		locked *time.Duration // lock end relative to now
	}{
		{stale, 25 * time.Hour, nil},
		{staleExpiredLock, 25 * time.Hour, ptr(-24 * time.Hour)},
		{staleRunningLock, 25 * time.Hour, ptr(time.Hour)},
		{fresh, time.Hour, nil},
	} {
		var lock *int64
		if r.locked != nil {
			lock = ptr(r.locked.Microseconds())
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO platform.auth_throttle (key, attempts, window_started_at, locked_until, updated_at)
			VALUES ($1, 1, now() - $2::bigint * interval '1 microsecond',
			        now() + $3::bigint * interval '1 microsecond', now() - $2::bigint * interval '1 microsecond')`,
			r.key, r.age.Microseconds(), lock)
		if err != nil {
			t.Fatal(err)
		}
	}

	runCleanup(t, pool)

	for key, want := range map[string]int{stale: 0, staleExpiredLock: 0, staleRunningLock: 1, fresh: 1} {
		if n, _ := failures(t, pool, key); n != want {
			t.Errorf("row %s: attempts %d, want %d", key, n, want)
		}
	}
}

func TestCleanupWorksThroughMoreThanOneBatch(t *testing.T) {
	_, _, pool := newTestThrottle(t)
	ctx := context.Background()
	prefix := "id:zt-prune-" + randHex(6) + "-"
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM platform.auth_throttle WHERE key LIKE $1`, prefix+"%")
	})
	if _, err := pool.Exec(ctx, `
		INSERT INTO platform.auth_throttle (key, attempts, window_started_at, updated_at)
		SELECT $1 || g, 1, now() - interval '26 hours', now() - interval '25 hours' FROM generate_series(1, $2) g`,
		prefix, cleanupBatch+20); err != nil {
		t.Fatal(err)
	}

	runCleanup(t, pool)

	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM platform.auth_throttle WHERE key LIKE $1`, prefix+"%").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d old rows left, want 0", left)
	}
}

func ptr[T any](v T) *T { return &v }
