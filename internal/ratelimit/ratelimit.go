// Package ratelimit limits requests per tenant with a token bucket in Redis.
package ratelimit

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
)

// takeToken refills the bucket for the time that has passed, then tries to take
// one token. Redis runs a script as one step, so concurrent requests cannot
// take the same token. It uses the Redis clock, which all gateways share.
//
// KEYS[1] bucket, ARGV[1] bucket size, ARGV[2] tokens added per millisecond.
// Returns {allowed, whole tokens left, ms until a token is free, ms until full}.
var takeToken = redis.NewScript(`
local size, rate = tonumber(ARGV[1]), tonumber(ARGV[2])
local time = redis.call("TIME")
local now = time[1] * 1000 + math.floor(time[2] / 1000)

local bucket = redis.call("HMGET", KEYS[1], "tokens", "updated")
local tokens = tonumber(bucket[1]) or size
local updated = tonumber(bucket[2]) or now
now = math.max(now, updated)
tokens = math.min(size, tokens + (now - updated) * rate)

local allowed, wait = 0, 0
if tokens >= 1 then
    allowed = 1
    tokens = tokens - 1
else
    wait = math.ceil((1 - tokens) / rate)
end

local full = math.ceil((size - tokens) / rate)
redis.call("HSET", KEYS[1], "tokens", tokens, "updated", now)
redis.call("PEXPIRE", KEYS[1], full + 1000)
return {allowed, math.floor(tokens), wait, full}
`)

// Limit is a token bucket's size and refill rate.
type Limit struct {
	PerMinute int // tokens added per minute
	Burst     int // bucket size: how many requests may arrive at once
}

// Limiter applies a limit to each tenant.
type Limiter struct {
	redis   *redis.Client
	metrics *metrics.Metrics
	limit   Limit
}

// New returns a limiter.
func New(rdb *redis.Client, m *metrics.Metrics, limit Limit) *Limiter {
	return &Limiter{redis: rdb, metrics: m, limit: limit}
}

// limitFor uses the tenant's own limit if it has one. A tenant with only a
// rate gets a bucket of the same size.
func (l *Limiter) limitFor(t *tenant.Tenant) Limit {
	limit := l.limit
	if t.RatePerMinute > 0 {
		limit = Limit{PerMinute: t.RatePerMinute, Burst: t.RatePerMinute}
	}
	if t.RateBurst > 0 {
		limit.Burst = t.RateBurst
	}
	return limit
}

type result struct {
	allowed    bool
	remaining  int64
	retryAfter time.Duration
	untilFull  time.Duration
}

func (l *Limiter) take(ctx context.Context, tenantID string, limit Limit) (result, error) {
	// One deadline for the whole check, including connecting and retrying.
	ctx, cancel := context.WithTimeout(ctx, l.redis.Options().ReadTimeout)
	defer cancel()
	perMs := float64(limit.PerMinute) / float64(time.Minute.Milliseconds())
	v, err := takeToken.Run(ctx, l.redis, []string{"ratelimit:bucket:" + tenantID}, limit.Burst, perMs).Int64Slice()
	if err != nil {
		return result{}, err
	}
	if len(v) != 4 {
		return result{}, fmt.Errorf("unexpected script reply %v", v)
	}
	return result{
		allowed:    v[0] == 1,
		remaining:  v[1],
		retryAfter: time.Duration(v[2]) * time.Millisecond,
		untilFull:  time.Duration(v[3]) * time.Millisecond,
	}, nil
}

// Middleware answers 429 when the tenant has no tokens left, and 503 when
// Redis cannot be asked.
func (l *Limiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t, ok := tenant.FromContext(r.Context())
		if !ok {
			httpx.Error(w, http.StatusUnauthorized, "missing_api_key", "No tenant for this request.")
			return
		}
		limit := l.limitFor(t)
		info := reqinfo.From(r.Context())
		info.Begin()
		res, err := l.take(r.Context(), t.ID, limit)
		if err != nil {
			info.End("ratelimit", "unavailable")
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Rate limiter unavailable", map[string]any{"error": err.Error()})
			w.Header().Set("Retry-After", "5")
			httpx.Error(w, http.StatusServiceUnavailable, "service_unavailable", "The gateway cannot check rate limits right now. Try again shortly.")
			return
		}

		h := w.Header()
		h.Set("X-RateLimit-Limit", strconv.Itoa(limit.PerMinute))
		h.Set("X-RateLimit-Remaining", strconv.FormatInt(res.remaining, 10))
		h.Set("X-RateLimit-Reset", ceilSeconds(res.untilFull)) // seconds until the bucket is full

		if !res.allowed {
			info.End("ratelimit", "blocked")
			l.metrics.RateLimited(t.ID)
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Rate limit exceeded", map[string]any{"limit": limit.PerMinute})
			h.Set("Retry-After", ceilSeconds(res.retryAfter))
			httpx.Error(w, http.StatusTooManyRequests, "rate_limited",
				fmt.Sprintf("Limit of %d requests per minute reached.", limit.PerMinute))
			return
		}
		decisionlog.LogDecision(r, decisionlog.DecisionAllow, "Rate limit OK", map[string]any{"remaining": res.remaining})
		info.End("ratelimit", "ok")
		next.ServeHTTP(w, r)
	})
}

func ceilSeconds(d time.Duration) string { return strconv.Itoa(int(math.Ceil(d.Seconds()))) }
