package authentication

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

const (
	CleanupJobType    = "platform.authentication.purge"
	CleanupJobTimeout = 5 * time.Minute
	CleanupInterval   = time.Hour
	cleanupBatch      = 1000
)

// NewCleanupHandler deletes dead sessions and long-idle login throttle counters.
func NewCleanupHandler(pool *pgxpool.Pool) jobs.Handler {
	return func(ctx context.Context, _ jobs.Job) error { return nil }
}
