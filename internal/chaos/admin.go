package chaos

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

// Limits caps how much chaos one request may start.
type Limits struct {
	MaxDelay    time.Duration
	MaxDuration time.Duration
}

var (
	// AdminLimits apply to callers with the admin token.
	AdminLimits = Limits{MaxDelay: 30 * time.Second, MaxDuration: 10 * time.Minute}
	// PublicLimits apply to anonymous visitors of the public demo.
	PublicLimits = Limits{MaxDelay: 3 * time.Second, MaxDuration: 20 * time.Second}
)

// PublicCooldown is the quiet time after chaos before a visitor may start it
// again, so that visitors cannot keep the demo broken.
const PublicCooldown = 10 * time.Second

// Request is the JSON body that starts chaos.
type Request struct {
	FailBackend bool   `json:"fail_backend"`
	SlowMs      int    `json:"slow_ms"`
	DropPercent int    `json:"drop_percent"`
	DurationSec int    `json:"duration_sec"`
	Route       string `json:"route"` // empty = all routes
}

func (req Request) config(limits Limits, routes []string) (Config, error) {
	maxDelay, maxDuration := limits.MaxDelay.Milliseconds(), int(limits.MaxDuration.Seconds())
	switch {
	case req.DurationSec < 1 || req.DurationSec > maxDuration:
		return Config{}, fmt.Errorf("duration_sec must be between 1 and %d", maxDuration)
	case req.SlowMs < 0 || int64(req.SlowMs) > maxDelay:
		return Config{}, fmt.Errorf("slow_ms must be between 0 and %d", maxDelay)
	case req.DropPercent < 0 || req.DropPercent > 100:
		return Config{}, errors.New("drop_percent must be between 0 and 100")
	case !req.FailBackend && req.SlowMs == 0 && req.DropPercent == 0:
		return Config{}, errors.New("set at least one of fail_backend, slow_ms, drop_percent")
	case req.Route != "" && !slices.Contains(routes, req.Route):
		return Config{}, fmt.Errorf("route must be empty or one of %v", routes)
	}
	cfg := Config{
		Route:     req.Route,
		Delay:     time.Duration(req.SlowMs) * time.Millisecond,
		DropRate:  req.DropPercent,
		ExpiresAt: time.Now().Add(time.Duration(req.DurationSec) * time.Second),
	}
	if req.FailBackend {
		cfg.ErrorRate = 100
	}
	return cfg, nil
}

// StartHandler handles POST /admin/chaos. With public set it applies the
// limits for anonymous visitors.
func (c *Controller) StartHandler(routes []string, public bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req Request
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		body.DisallowUnknownFields()
		if err := body.Decode(&req); err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid_json", "Body must be a JSON object: "+err.Error())
			return
		}
		limits := AdminLimits
		if public {
			limits = PublicLimits
		}
		cfg, err := req.config(limits, routes)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid_chaos", err.Error())
			return
		}
		if public {
			if wait := c.SetPublic(cfg); wait > 0 {
				seconds := ceilSeconds(wait)
				w.Header().Set("Retry-After", strconv.Itoa(seconds))
				httpx.Error(w, http.StatusConflict, "chaos_busy",
					fmt.Sprintf("Chaos is running or cooling down. Try again in %d seconds.", seconds))
				return
			}
		} else {
			c.Set(cfg)
		}
		decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Chaos started", map[string]any{"config": req, "public": public})
		c.StatusHandler(w, r)
	}
}

// RecoverHandler handles POST /admin/chaos/recover.
func (c *Controller) RecoverHandler(w http.ResponseWriter, r *http.Request) {
	c.Clear()
	decisionlog.LogDecision(r, decisionlog.DecisionChaos, "Chaos stopped", nil)
	c.StatusHandler(w, r)
}

// Status is the JSON shape of GET /admin/chaos/status.
type Status struct {
	Enabled      bool   `json:"enabled"`
	Route        string `json:"route,omitempty"`
	DelayMs      int64  `json:"delay_ms"`
	ErrorPercent int    `json:"error_percent"`
	DropPercent  int    `json:"drop_percent"`
	RemainingSec int    `json:"remaining_sec"`
	// PublicWaitSec is how long until a visitor may start chaos again.
	PublicWaitSec int   `json:"public_wait_sec"`
	Stats         Stats `json:"stats"`
}

// StatusHandler reports the current state.
func (c *Controller) StatusHandler(w http.ResponseWriter, r *http.Request) {
	cfg, active := c.Active()
	c.mu.Lock()
	wait := c.publicWait()
	c.mu.Unlock()
	status := Status{Enabled: active, PublicWaitSec: ceilSeconds(wait), Stats: c.Stats()}
	if active {
		status.Route = cfg.Route
		status.DelayMs = cfg.Delay.Milliseconds()
		status.ErrorPercent = cfg.ErrorRate
		status.DropPercent = cfg.DropRate
		status.RemainingSec = ceilSeconds(time.Until(cfg.ExpiresAt))
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, status)
}

func ceilSeconds(d time.Duration) int { return int(math.Ceil(d.Seconds())) }
