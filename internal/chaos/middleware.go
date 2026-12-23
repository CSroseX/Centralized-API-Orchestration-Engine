package chaos

import (
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

// Middleware applies the active faults to each request.
func (c *Controller) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.count(func(s *Stats) { s.TotalRequests++ })
		cfg, active := c.Active()
		if !active || (cfg.Route != "" && cfg.Route != reqinfo.From(r.Context()).Route) {
			next.ServeHTTP(w, r)
			return
		}

		if cfg.Delay > 0 {
			c.count(func(s *Stats) { s.DelayedRequests++ })
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Injected delay", map[string]any{"delay_ms": cfg.Delay.Milliseconds()})
			time.Sleep(cfg.Delay)
		}
		if rand.IntN(100) < cfg.ErrorRate {
			c.count(func(s *Stats) { s.FailedRequests++ })
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Injected failure", nil)
			httpx.Error(w, http.StatusServiceUnavailable, "chaos_failure", "Backend failure injected by chaos testing.")
			return
		}
		if rand.IntN(100) < cfg.DropRate {
			c.count(func(s *Stats) { s.DroppedRequests++ })
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Dropped request", nil)
			httpx.Error(w, http.StatusGatewayTimeout, "chaos_drop", "Request dropped by chaos testing.")
			return
		}
		next.ServeHTTP(w, r)
	})
}
