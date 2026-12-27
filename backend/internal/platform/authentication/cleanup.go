package authentication

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

const (
	CleanupJobType    = "platform.authentication.purge"
	CleanupJobTimeout = 5 * time.Minute
	CleanupInterval   = time.Hour
	// cleanupBatch bounds one delete statement, cleanupMaxBatches one run; a
	// backlog is worked off by the following runs.
	cleanupBatch      = 1000
	cleanupMaxBatches = 100
	// throttleRetention is how long an idle login throttle counter is kept.
	throttleRetention = 24 * time.Hour
)

// Both statements take the batch size as $1 and judge age by database time.
// Expired means past the absolute lifetime; an idle-expired session is already
// unusable and goes when its absolute lifetime ends.
const deleteDeadSessionsSQL = `
DELETE FROM platform.sessions WHERE id IN (
	SELECT id FROM platform.sessions
	WHERE absolute_expires_at <= now() OR revoked_at IS NOT NULL
	LIMIT $1)`

// The condition is repeated on the outer DELETE so that a counter which a
// login reserves concurrently survives. A running lock is never deleted.
const idleThrottle = `updated_at < now() - $2::bigint * interval '1 microsecond' AND (locked_until IS NULL OR locked_until <= now())`

const deleteIdleThrottleSQL = `
DELETE FROM platform.auth_throttle WHERE key IN (
	SELECT key FROM platform.auth_throttle WHERE ` + idleThrottle + `
	ORDER BY updated_at LIMIT $1)
AND ` + idleThrottle

// NewCleanupHandler deletes dead sessions and long-idle login throttle counters.
func NewCleanupHandler(pool *pgxpool.Pool) jobs.Handler {
	return func(ctx context.Context, _ jobs.Job) error {
		if err := deleteInBatches(ctx, pool, deleteDeadSessionsSQL); err != nil {
			return fmt.Errorf("delete dead sessions: %w", err)
		}
		if err := deleteInBatches(ctx, pool, deleteIdleThrottleSQL, throttleRetention.Microseconds()); err != nil {
			return fmt.Errorf("delete idle login throttle rows: %w", err)
		}
		return nil
	}
}

func deleteInBatches(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) error {
	args = append([]any{cleanupBatch}, args...)
	for range cleanupMaxBatches {
		tag, err := pool.Exec(ctx, sql, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() < cleanupBatch {
			return nil
		}
	}
	return nil
}
