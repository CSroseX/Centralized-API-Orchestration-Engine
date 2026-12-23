package ratelimit

import (
	"net/http"
	"time"

	"github.com/CSroseX/Multi-tenant-Distributed-API-Gateway/internal/decisionlog"
	"github.com/CSroseX/Multi-tenant-Distributed-API-Gateway/internal/tenant"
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
	redis  *redis.Client
	limit  int
	refill time.Duration
}

// constructor to make rate limiting configurable.
func NewRateLimiter(redis *redis.Client, limit int, refill time.Duration) *RateLimiter {
	return &RateLimiter{
		redis:  redis,
		limit:  limit,
		refill: refill,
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

		allowed, err := rateLimitScript.Run(r.Context(), rl.redis, []string{key}, refillSec, rl.limit).Int64()
		if err != nil || allowed == 0 {
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Rate limit exceeded", map[string]any{
				"tenant": t.ID,
				"limit":  rl.limit,
			})
			http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
			return
		}

		decisionlog.LogDecision(r, decisionlog.DecisionAllow, "Rate limit OK", map[string]any{
			"tenant": t.ID,
			"limit":  rl.limit,
		})

		next.ServeHTTP(w, r)
	})
}
