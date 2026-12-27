package events

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PurgeProcessed is not implemented yet.
func PurgeProcessed(_ context.Context, _ *pgxpool.Pool, _, _ int) (int64, error) { return 0, nil }
