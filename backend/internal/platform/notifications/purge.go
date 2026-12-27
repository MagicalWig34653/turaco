package notifications

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

const (
	// PurgeJobType is the notification retention job. It is scheduled only when NOTIFICATION_RETENTION_DAYS is not 0.
	PurgeJobType = "notifications.purge"
	// PurgeJobTimeout bounds one run.
	PurgeJobTimeout = 10 * time.Minute
	// PurgeInterval is how often the retention job runs.
	PurgeInterval = 6 * time.Hour

	purgeBatch      = 5000
	purgeMaxBatches = 40
)

// PurgeRead deletes notifications, with their deliveries, that were read more than retentionDays ago, in batches of
// batch rows and at most 40 batches. Unread notifications and notifications with a pending or sending delivery are
// never deleted. retentionDays <= 0 deletes nothing.
//
// Some reminder jobs use the stored row as their dedupe key, for windows of up to 15 days; configuration therefore
// refuses a retention below 30 days.
func PurgeRead(ctx context.Context, pool *pgxpool.Pool, retentionDays, batch int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	var total int64
	for range purgeMaxBatches {
		tag, err := pool.Exec(ctx, `
			DELETE FROM platform.notifications WHERE id IN (
				SELECT n.id FROM platform.notifications n
				WHERE n.read_at < now() - make_interval(days => $1)
				  AND NOT EXISTS (SELECT 1 FROM platform.notification_deliveries d
				                  WHERE d.notification_id = n.id AND d.status IN ('pending', 'sending'))
				LIMIT $2
				FOR UPDATE OF n SKIP LOCKED)`, retentionDays, batch)
		if err != nil {
			return total, fmt.Errorf("purge read notifications: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < int64(batch) {
			break
		}
	}
	return total, nil
}

// NewPurgeHandler runs PurgeRead with the configured retention.
func NewPurgeHandler(pool *pgxpool.Pool, retentionDays int) jobs.Handler {
	return func(ctx context.Context, _ jobs.Job) error {
		_, err := PurgeRead(ctx, pool, retentionDays, purgeBatch)
		return err
	}
}
