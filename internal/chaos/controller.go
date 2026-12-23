// Package chaos injects delays, failures and drops into live traffic.
package chaos

import (
	"sync"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
)

// Config describes the faults to inject. The zero value injects nothing.
type Config struct {
	Route     string        // empty = all routes
	Delay     time.Duration // added to every request
	ErrorRate int           // percent of requests answered with 503
	DropRate  int           // percent of requests dropped with 504
	ExpiresAt time.Time
}

// Stats counts what happened to requests that reached the chaos layer.
type Stats struct {
	TotalRequests   int64 `json:"total_requests"`
	DroppedRequests int64 `json:"dropped_requests"`
	FailedRequests  int64 `json:"failed_requests"`
	DelayedRequests int64 `json:"delayed_requests"`
}

// Controller holds the chaos state of one gateway process.
type Controller struct {
	metrics *metrics.Metrics

	mu     sync.Mutex
	config Config
	stats  Stats
}

// NewController returns a controller with chaos off.
func NewController(m *metrics.Metrics) *Controller { return &Controller{metrics: m} }

// Active returns the current config, and false when chaos is off or expired.
func (c *Controller) Active() (Config, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.config, time.Now().Before(c.config.ExpiresAt)
}

// Set starts chaos. It ends by itself at cfg.ExpiresAt.
func (c *Controller) Set(cfg Config) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.config = cfg
}

// SetPublic starts chaos for an anonymous visitor, unless chaos is running or
// ended less than PublicCooldown ago. It returns how long to wait, or 0 if
// chaos started.
func (c *Controller) SetPublic(cfg Config) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := c.publicWait(); wait > 0 {
		return wait
	}
	c.config = cfg
	return 0
}

func (c *Controller) publicWait() time.Duration {
	if c.config.ExpiresAt.IsZero() {
		return 0
	}
	return max(0, time.Until(c.config.ExpiresAt.Add(PublicCooldown)))
}

// Clear stops chaos.
func (c *Controller) Clear() { c.Set(Config{}) }

// Stats returns a copy of the counters.
func (c *Controller) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *Controller) count(update func(*Stats)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	update(&c.stats)
}
