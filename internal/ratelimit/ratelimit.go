package ratelimit

import (
	"context"
	"net/http"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
	"github.com/redis/go-redis/v9"
)

// rateLimitScript counts and checks a request in one atomic step, so concurrent
// requests cannot all pass on the same stale count.
var rateLimitScript = redis.NewScript(`
local current = redis.call("INCR", KEYS[1])
if current == 1 then
    redis.call("EXPIRE", KEYS[1], ARGV[1])
end
if current > tonumber(ARGV[2]) then
    return 0
end
return 1
`)

type RateLimiter struct {
	redis   *redis.Client
	metrics *metrics.Metrics
	limit   int
	refill  time.Duration
}

// constructor to make rate limiting configurable.
func NewRateLimiter(redis *redis.Client, m *metrics.Metrics, limit int, refill time.Duration) *RateLimiter {
	return &RateLimiter{
		redis:   redis,
		metrics: m,
		limit:   limit,
		refill:  refill,
	}
}

func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenant.FromContext(r.Context())
		if !ok {
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Tenant not found for rate limiting", nil)
			http.Error(w, "Tenant not found", http.StatusUnauthorized)
			return
		}

		key := "ratelimit:" + t.ID

		refillSec := int(rl.refill.Seconds())
		if refillSec < 1 {
			refillSec = 1
		}

		// One deadline for the whole check, including connecting and retrying.
		ctx, cancel := context.WithTimeout(r.Context(), rl.redis.Options().ReadTimeout)
		defer cancel()
		allowed, err := rateLimitScript.Run(ctx, rl.redis, []string{key}, refillSec, rl.limit).Int64()
		if err != nil {
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Rate limiter unavailable", map[string]any{"error": err.Error()})
			w.Header().Set("Retry-After", "5")
			httpx.Error(w, http.StatusServiceUnavailable, "service_unavailable", "The gateway cannot check rate limits right now. Try again shortly.")
			return
		}
		if allowed == 0 {
			rl.metrics.RateLimited(t.ID)
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Rate limit exceeded", map[string]any{
				"limit": rl.limit,
			})
			http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
			return
		}

		decisionlog.LogDecision(r, decisionlog.DecisionAllow, "Rate limit OK", map[string]any{
			"limit": rl.limit,
		})

		next.ServeHTTP(w, r)
	})
}
