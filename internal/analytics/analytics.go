// Package analytics keeps per-tenant usage totals in Redis.
package analytics

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	keyPrefix = "analytics:tenant:"
	retention = 30 * 24 * time.Hour // since the tenant's last request
	queueSize = 4096
	batchSize = 256
)

// RouteStats is one tenant's usage of one route.
type RouteStats struct {
	Requests     int64   `json:"requests"`
	ClientErrors int64   `json:"client_errors"` // 4xx, including rate limited
	ServerErrors int64   `json:"server_errors"` // 5xx
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

type event struct {
	tenantID, route string
	status          int
	duration        time.Duration
}

// Analytics writes usage in the background, so Redis never slows requests.
type Analytics struct {
	redis   *redis.Client
	timeout time.Duration
	events  chan event
	quit    chan struct{}
	done    chan struct{}
	lost    atomic.Int64
}

// New starts the background writer. Call Close to flush it.
func New(rdb *redis.Client) *Analytics {
	a := &Analytics{
		redis:   rdb,
		timeout: 2 * time.Second,
		events:  make(chan event, queueSize),
		quit:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	go a.run()
	return a
}

// Record queues one finished request. It never blocks: if Redis cannot keep
// up, events are dropped and the number lost is logged.
func (a *Analytics) Record(tenantID, route string, status int, duration time.Duration) {
	select {
	case a.events <- event{tenantID, route, status, duration}:
	default:
		a.lost.Add(1)
	}
}

// Close writes the queued events and stops. Events recorded later are ignored:
// upgraded connections can outlive the HTTP server.
func (a *Analytics) Close() {
	close(a.quit)
	<-a.done
}

func (a *Analytics) run() {
	defer close(a.done)
	for {
		select {
		case e := <-a.events:
			a.writeBatch(e)
		case <-a.quit:
			for len(a.events) > 0 {
				a.writeBatch(<-a.events)
			}
			return
		}
	}
}

func (a *Analytics) writeBatch(first event) {
	batch := []event{first}
	for len(batch) < batchSize && len(a.events) > 0 {
		batch = append(batch, <-a.events)
	}
	if err := a.write(batch); err != nil {
		a.lost.Add(int64(len(batch)))
		slog.Error("analytics write failed", "error", err)
	}
	if lost := a.lost.Swap(0); lost > 0 {
		slog.Warn("analytics events lost", "count", lost)
	}
}

// write adds a batch to one hash per tenant, with fields such as "/users|requests".
func (a *Analytics) write(batch []event) error {
	totals := map[string]map[string]int64{}
	for _, e := range batch {
		t := totals[e.tenantID]
		if t == nil {
			t = map[string]int64{}
			totals[e.tenantID] = t
		}
		t[e.route+"|requests"]++
		t[e.route+"|latency_us"] += e.duration.Microseconds()
		switch {
		case e.status >= 500:
			t[e.route+"|server_errors"]++
		case e.status >= 400:
			t[e.route+"|client_errors"]++
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	_, err := a.redis.Pipelined(ctx, func(p redis.Pipeliner) error {
		for tenantID, fields := range totals {
			for field, n := range fields {
				p.HIncrBy(ctx, keyPrefix+tenantID, field, n)
			}
			p.Expire(ctx, keyPrefix+tenantID, retention)
		}
		return nil
	})
	return err
}

// Fetch returns a tenant's usage by route.
func (a *Analytics) Fetch(ctx context.Context, tenantID string) (map[string]RouteStats, error) {
	fields, err := a.redis.HGetAll(ctx, keyPrefix+tenantID).Result()
	if err != nil {
		return nil, err
	}
	stats := map[string]RouteStats{}
	latency := map[string]int64{}
	for field, value := range fields {
		route, name, _ := strings.Cut(field, "|")
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, err
		}
		s := stats[route]
		switch name {
		case "requests":
			s.Requests = n
		case "client_errors":
			s.ClientErrors = n
		case "server_errors":
			s.ServerErrors = n
		case "latency_us":
			latency[route] = n
		}
		stats[route] = s
	}
	for route, s := range stats {
		if s.Requests > 0 {
			s.AvgLatencyMs = float64(latency[route]) / float64(s.Requests) / 1000
			stats[route] = s
		}
	}
	return stats, nil
}
