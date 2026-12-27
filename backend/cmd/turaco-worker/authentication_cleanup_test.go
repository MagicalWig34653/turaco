package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/jobs"
)

// TestAuthenticationCleanupIsScheduledAndRuns lets the real runner enqueue and execute the job by itself.
func TestAuthenticationCleanupIsScheduledAndRuns(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	clearJobs := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM platform.jobs WHERE job_type = $1`, authentication.CleanupJobType)
	}
	clearJobs()
	t.Cleanup(clearJobs)
	var id string
	if err := pool.QueryRow(ctx, `
		INSERT INTO platform.sessions (token_hash, user_id, auth_method, idle_expires_at, absolute_expires_at)
		VALUES (sha256(convert_to(uuidv7()::text, 'UTF8')), uuidv7(), 'zt-worker-cleanup', now() - interval '2 hours', now() - interval '1 hour')
		RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM platform.sessions WHERE id = $1`, id) })

	runner := jobs.NewRunner(pool, jobs.RunnerOptions{PollInterval: 50 * time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := registerAuthenticationCleanup(runner, pool); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	runCtx, stop := context.WithCancel(ctx)
	go func() { defer close(stopped); _ = runner.Run(runCtx) }()
	defer func() { stop(); <-stopped }()

	for {
		var left int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM platform.sessions WHERE id = $1`, id).Scan(&left); err != nil {
			t.Fatalf("expired session was not deleted by the worker: %v", err)
		}
		if left == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
