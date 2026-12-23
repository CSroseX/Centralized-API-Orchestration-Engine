package ratelimit_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/ratelimit"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func setupTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("failed to start miniredis: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	return mr, rdb
}

func attachTenantContext(req *http.Request, tenantID string) *http.Request {
	t := &tenant.Tenant{ID: tenantID, Name: "Test Tenant " + tenantID}
	ctx := tenant.WithContext(req.Context(), t)
	return req.WithContext(ctx)
}

func TestRateLimiter(t *testing.T) {
	mr, rdb := setupTestRedis(t)
	defer mr.Close()
	defer rdb.Close()

	limit := 3
	refill := 2 * time.Second
	rl := ratelimit.NewRateLimiter(rdb, metrics.New(), limit, refill)

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})
	handler := rl.Middleware(nextHandler)

	t.Run("Allowed and Rejected Requests", func(t *testing.T) {
		mr.FlushAll()
		// First 3 requests should succeed
		for i := 1; i <= limit; i++ {
			req := httptest.NewRequest("GET", "/users", nil)
			req = attachTenantContext(req, "tenantA")
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("request %d: expected 200 OK, got %d", i, rec.Code)
			}
		}

		// 4th request should be rejected (429)
		req := httptest.NewRequest("GET", "/users", nil)
		req = attachTenantContext(req, "tenantA")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusTooManyRequests {
			t.Errorf("expected 429 Too Many Requests, got %d", rec.Code)
		}
	})

	t.Run("Window Refill", func(t *testing.T) {
		mr.FlushAll()
		// Exhaust limit
		for i := 0; i < limit; i++ {
			req := httptest.NewRequest("GET", "/users", nil)
			req = attachTenantContext(req, "tenantA")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
		}

		// Verify blocked
		req := httptest.NewRequest("GET", "/users", nil)
		req = attachTenantContext(req, "tenantA")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 before refill, got %d", rec.Code)
		}

		// Fast-forward time past refill window
		mr.FastForward(3 * time.Second)

		// Request after refill should succeed
		req2 := httptest.NewRequest("GET", "/users", nil)
		req2 = attachTenantContext(req2, "tenantA")
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, req2)

		if rec2.Code != http.StatusOK {
			t.Errorf("expected 200 OK after refill, got %d", rec2.Code)
		}
	})

	t.Run("Per-Tenant Isolation", func(t *testing.T) {
		mr.FlushAll()
		// Exhaust tenantA limit
		for i := 0; i < limit+1; i++ {
			req := httptest.NewRequest("GET", "/users", nil)
			req = attachTenantContext(req, "tenantA")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
		}

		// tenantA is blocked
		reqA := httptest.NewRequest("GET", "/users", nil)
		reqA = attachTenantContext(reqA, "tenantA")
		recA := httptest.NewRecorder()
		handler.ServeHTTP(recA, reqA)
		if recA.Code != http.StatusTooManyRequests {
			t.Errorf("expected tenantA to be blocked (429), got %d", recA.Code)
		}

		// tenantB should still be allowed
		reqB := httptest.NewRequest("GET", "/users", nil)
		reqB = attachTenantContext(reqB, "tenantB")
		recB := httptest.NewRecorder()
		handler.ServeHTTP(recB, reqB)
		if recB.Code != http.StatusOK {
			t.Errorf("expected tenantB to be allowed (200), got %d", recB.Code)
		}
	})

	t.Run("Missing Tenant Context Blocked", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/users", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 Unauthorized for missing tenant context, got %d", rec.Code)
		}
	})
}

// Simultaneous requests must never exceed the limit. Repeated because a
// check-then-update race does not show up on every run.
func TestRateLimiterConcurrentRequests(t *testing.T) {
	const limit, requests, rounds = 5, 50, 20

	mr, rdb := setupTestRedis(t)
	defer mr.Close()
	defer rdb.Close()

	var allowed atomic.Int64
	handler := ratelimit.NewRateLimiter(rdb, metrics.New(), limit, time.Minute).Middleware(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed.Add(1)
		}))

	for round := 1; round <= rounds; round++ {
		mr.FlushAll()
		allowed.Store(0)

		var wg sync.WaitGroup
		for i := 0; i < requests; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := attachTenantContext(httptest.NewRequest("GET", "/users", nil), "tenantA")
				handler.ServeHTTP(httptest.NewRecorder(), req)
			}()
		}
		wg.Wait()

		if got := allowed.Load(); got != limit {
			t.Fatalf("round %d: expected exactly %d allowed requests, got %d", round, limit, got)
		}
	}
}
