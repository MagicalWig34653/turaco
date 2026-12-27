package events

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

const (
	// PurgeJobType is the outbox retention job. It is scheduled only when OUTBOX_RETENTION_DAYS is not 0.
	PurgeJobType = "platform.outbox.purge"
	// PurgeJobTimeout bounds one run.
	PurgeJobTimeout = 10 * time.Minute
	// PurgeInterval is how often the retention job runs.
	PurgeInterval = 6 * time.Hour

	purgeBatch      = 5000
	purgeMaxBatches = 40
)

// PurgeProcessed deletes events that were processed more than retentionDays ago, in batches of batch rows and at
// most 40 batches; a backlog is worked off by the following runs. Pending, processing and failed events are never
// deleted. retentionDays <= 0 deletes nothing.
func PurgeProcessed(ctx context.Context, pool *pgxpool.Pool, retentionDays, batch int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	var total int64
	for range purgeMaxBatches {
		tag, err := pool.Exec(ctx, `
			DELETE FROM platform.outbox_events WHERE id IN (
				SELECT id FROM platform.outbox_events
				WHERE status = 'processed' AND processed_at < now() - make_interval(days => $1)
				LIMIT $2
				FOR UPDATE SKIP LOCKED)`, retentionDays, batch)
		if err != nil {
			return total, fmt.Errorf("purge processed outbox events: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(batch) {
			break
		}
	}
	return total, nil
}

// NewPurgeHandler runs PurgeProcessed with the configured retention.
func NewPurgeHandler(pool *pgxpool.Pool, retentionDays int) jobs.Handler {
	return func(ctx context.Context, _ jobs.Job) error {
		_, err := PurgeProcessed(ctx, pool, retentionDays, purgeBatch)
		return err
	}
}
