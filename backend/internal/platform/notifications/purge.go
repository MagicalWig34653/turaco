package notifications

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PurgeRead is not implemented yet.
func PurgeRead(_ context.Context, _ *pgxpool.Pool, _, _ int) (int64, error) { return 0, nil }
