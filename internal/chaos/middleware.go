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
		info := reqinfo.From(r.Context())
		info.Begin()
		cfg, active := c.Active()
		if !active || (cfg.Route != "" && cfg.Route != reqinfo.From(r.Context()).Route) {
			info.End("chaos", "off")
			next.ServeHTTP(w, r)
			return
		}

		outcome := "spared" // chaos is on but left this request alone
		if cfg.Delay > 0 {
			outcome = "delayed"
			c.count(func(s *Stats) { s.DelayedRequests++ })
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Injected delay", map[string]any{"delay_ms": cfg.Delay.Milliseconds()})
			select {
			case <-time.After(cfg.Delay):
			case <-r.Context().Done():
				info.End("chaos", "client_left")
				w.WriteHeader(httpx.StatusClientClosedRequest)
				return
			}
		}
		if rand.IntN(100) < cfg.ErrorRate {
			c.count(func(s *Stats) { s.FailedRequests++ })
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Injected failure", nil)
			info.End("chaos", "failed")
			httpx.Error(w, http.StatusServiceUnavailable, "chaos_failure", "Backend failure injected by chaos testing.")
			return
		}
		if rand.IntN(100) < cfg.DropRate {
			c.count(func(s *Stats) { s.DroppedRequests++ })
			c.metrics.Dropped(info.Route, info.TenantID)
			decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Dropped request", nil)
			info.End("chaos", "dropped")
			httpx.Error(w, http.StatusGatewayTimeout, "chaos_drop", "Request dropped by chaos testing.")
			return
		}
		info.End("chaos", outcome)
		next.ServeHTTP(w, r)
	})
}
