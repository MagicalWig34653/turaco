package transport_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai/transport"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
)

// The API runs the bearer paths behind the database-backed throttle; its key must satisfy the table constraint.
func TestBearerPathsPassTheDatabaseThrottle(t *testing.T) {
	pool := dbtest.Pool(t)
	reset := func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM platform.auth_throttle WHERE key LIKE '%198.51.100.7'`)
	}
	reset()
	t.Cleanup(reset)
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := transport.ThrottleBearerPaths(authentication.NewThrottle(pool, authentication.ThrottleConfig{}, nil), nil)(next)
	for _, path := range transport.BearerPaths {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr = "198.51.100.7:4711"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	// Still throttled: the limit is shared by the bearer paths per client address.
	last := 0
	for range 120 {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/token", nil)
		r.RemoteAddr = "198.51.100.7:4711"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		last = w.Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("after the limit: %d, want 429", last)
	}
}
