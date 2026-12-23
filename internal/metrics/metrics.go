// Package metrics records request metrics in a Prometheus registry and serves
// them as Prometheus text and as JSON. The registry is the only copy of the
// data and is safe for concurrent use.
package metrics

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

const (
	requestsName    = "api_gateway_requests_total"
	durationName    = "api_gateway_request_duration_seconds"
	errorsName      = "api_gateway_errors_total"
	droppedName     = "api_gateway_requests_dropped_total"
	rateLimitedName = "api_gateway_rate_limit_blocks_total"
)

// Metrics holds the gateway's counters and histograms.
type Metrics struct {
	registry    *prometheus.Registry
	requests    *prometheus.CounterVec
	duration    *prometheus.HistogramVec
	errors      *prometheus.CounterVec
	dropped     *prometheus.CounterVec
	rateLimited *prometheus.CounterVec
}

// New creates an independent set of metrics.
func New() *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	factory := promauto.With(reg)
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		return factory.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
	}
	return &Metrics{
		registry:    reg,
		requests:    counter(requestsName, "Requests by route, tenant and status.", "route", "tenant", "status"),
		errors:      counter(errorsName, "Responses with a 5xx status.", "route", "tenant"),
		dropped:     counter(droppedName, "Requests dropped by chaos.", "route", "tenant"),
		rateLimited: counter(rateLimitedName, "Requests rejected by the rate limiter.", "tenant"),
		duration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    durationName,
			Help:    "Request duration in seconds.",
			Buckets: []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		}, []string{"route", "tenant"}),
	}
}

// Request records a finished request. Only 5xx responses count as errors:
// 401 and 429 are the gateway working as intended.
func (m *Metrics) Request(route, tenant string, status int, duration time.Duration) {
	m.requests.WithLabelValues(route, tenant, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(route, tenant).Observe(duration.Seconds())
	if status >= 500 {
		m.errors.WithLabelValues(route, tenant).Inc()
	}
}

// Dropped records a request dropped by chaos.
func (m *Metrics) Dropped(route, tenant string) { m.dropped.WithLabelValues(route, tenant).Inc() }

// RateLimited records a request rejected by the rate limiter.
func (m *Metrics) RateLimited(tenant string) { m.rateLimited.WithLabelValues(tenant).Inc() }

// Handler serves the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// JSONHandler serves a summary of the same data as JSON. Keys join the label
// values with ":", for example "/users:tenantA:200".
func (m *Metrics) JSONHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	families, err := m.registry.Gather()
	if err != nil {
		http.Error(w, "Could not read metrics", http.StatusInternalServerError)
		return
	}
	byName := make(map[string][]*dto.Metric, len(families))
	for _, family := range families {
		byName[family.GetName()] = family.GetMetric()
	}

	counts := func(name string, labels ...string) map[string]int64 {
		out := map[string]int64{}
		for _, metric := range byName[name] {
			out[key(metric, labels)] = int64(metric.GetCounter().GetValue())
		}
		return out
	}
	percentiles := map[string]map[string]float64{}
	for _, metric := range byName[durationName] {
		h := metric.GetHistogram()
		percentiles[key(metric, []string{"route", "tenant"})] = map[string]float64{
			"p50": quantileMillis(h, .50),
			"p95": quantileMillis(h, .95),
			"p99": quantileMillis(h, .99),
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]any{
		"requests_total":      counts(requestsName, "route", "tenant", "status"),
		"errors_total":        counts(errorsName, "route", "tenant"),
		"requests_dropped":    counts(droppedName, "route", "tenant"),
		"rate_limit_blocks":   counts(rateLimitedName, "tenant"),
		"latency_percentiles": percentiles,
	})
}

func key(metric *dto.Metric, labels []string) string {
	values := make([]string, len(labels))
	for i, name := range labels {
		for _, pair := range metric.GetLabel() {
			if pair.GetName() == name {
				values[i] = pair.GetValue()
			}
		}
	}
	return strings.Join(values, ":")
}

// quantileMillis estimates a quantile by interpolating inside its histogram
// bucket, the same way PromQL's histogram_quantile does.
func quantileMillis(h *dto.Histogram, q float64) float64 {
	rank := q * float64(h.GetSampleCount())
	lower, below := 0.0, 0.0
	for _, bucket := range h.GetBucket() {
		count := float64(bucket.GetCumulativeCount())
		if count >= rank && count > below {
			return 1000 * (lower + (bucket.GetUpperBound()-lower)*(rank-below)/(count-below))
		}
		lower, below = bucket.GetUpperBound(), count
	}
	return 1000 * lower // above the last bucket
}
