package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
)

// clock moves the fake Redis clock, so tests do not wait for refills.
type clock struct {
	redis *miniredis.Miniredis
	now   time.Time
}

func (c *clock) advance(d time.Duration) {
	c.now = c.now.Add(d)
	c.redis.SetTime(c.now)
	c.redis.FastForward(d) // key expiry
}

func newLimiter(t *testing.T, limit Limit) (http.Handler, *clock) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })
	c := &clock{redis: mr, now: time.Unix(1_800_000_000, 0)}
	mr.SetTime(c.now)
	return New(rdb, metrics.New(), limit).Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})), c
}

func send(h http.Handler, tenantID string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/users", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r.WithContext(tenant.WithContext(r.Context(), &tenant.Tenant{ID: tenantID})))
	return rec
}

// allowed sends n requests and returns how many got through.
func allowed(h http.Handler, tenantID string, n int) int {
	ok := 0
	for i := 0; i < n; i++ {
		if send(h, tenantID).Code == 200 {
			ok++
		}
	}
	return ok
}

func TestBucketEmptiesAndRefillsSteadily(t *testing.T) {
	h, clock := newLimiter(t, Limit{PerMinute: 60, Burst: 5}) // one token per second
	if got := allowed(h, "a", 10); got != 5 {
		t.Fatalf("burst: allowed %d, want 5", got)
	}
	clock.advance(900 * time.Millisecond)
	if got := allowed(h, "a", 1); got != 0 {
		t.Error("allowed before a whole token was back")
	}
	// The failed attempt must not lose the 0.9 tokens already earned.
	clock.advance(100 * time.Millisecond)
	if got := allowed(h, "a", 5); got != 1 {
		t.Errorf("after 1s: allowed %d, want 1", got)
	}
	clock.advance(time.Hour)
	if got := allowed(h, "a", 10); got != 5 {
		t.Errorf("after a long pause: allowed %d, want the bucket size 5", got)
	}
}

// The old fixed window let through 2x the limit around a window edge.
func TestNoDoubleBurstAcrossMinutes(t *testing.T) {
	h, clock := newLimiter(t, Limit{PerMinute: 5, Burst: 5})
	clock.advance(59 * time.Second)
	got := allowed(h, "a", 5)
	clock.advance(2 * time.Second)
	got += allowed(h, "a", 5)
	if got != 5 {
		t.Errorf("allowed %d requests within 2 seconds, want 5", got)
	}
}

func TestTenantsHaveSeparateBuckets(t *testing.T) {
	h, _ := newLimiter(t, Limit{PerMinute: 5, Burst: 2})
	allowed(h, "a", 3)
	if got := allowed(h, "b", 1); got != 1 {
		t.Error("tenant b blocked by tenant a")
	}
}

func TestResponseHeaders(t *testing.T) {
	h, _ := newLimiter(t, Limit{PerMinute: 30, Burst: 2}) // one token every 2 seconds
	for i, want := range []map[string]string{
		{"X-RateLimit-Limit": "30", "X-RateLimit-Remaining": "1", "X-RateLimit-Reset": "2", "Retry-After": ""},
		{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "4", "Retry-After": ""},
		{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "4", "Retry-After": "2"},
	} {
		rec := send(h, "a")
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("request %d: %s = %q, want %q", i+1, name, got, value)
			}
		}
	}
}

// Simultaneous requests must never exceed the limit. Repeated because a
// check-then-update race does not show up on every run.
func TestConcurrentRequests(t *testing.T) {
	const limit, requests, rounds = 5, 50, 20
	h, clock := newLimiter(t, Limit{PerMinute: limit, Burst: limit})
	for round := 1; round <= rounds; round++ {
		clock.redis.FlushAll()
		var ok atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < requests; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok.Add(int64(allowed(h, "a", 1)))
			}()
		}
		wg.Wait()
		if got := ok.Load(); got != limit {
			t.Fatalf("round %d: allowed %d, want %d", round, got, limit)
		}
	}
}

func TestTenantLimitOverridesDefault(t *testing.T) {
	l := New(nil, nil, Limit{PerMinute: 100, Burst: 50})
	for _, tt := range []struct {
		tenant tenant.Tenant
		want   Limit
	}{
		{tenant.Tenant{}, Limit{100, 50}},
		{tenant.Tenant{RatePerMinute: 10}, Limit{10, 10}},
		{tenant.Tenant{RatePerMinute: 10, RateBurst: 3}, Limit{10, 3}},
		{tenant.Tenant{RateBurst: 3}, Limit{100, 3}},
	} {
		if got := l.limitFor(&tt.tenant); got != tt.want {
			t.Errorf("%+v: got %+v, want %+v", tt.tenant, got, tt.want)
		}
	}
}
