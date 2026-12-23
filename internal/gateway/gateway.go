// Package gateway wires the middleware, routes and admin endpoints together.
package gateway

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/analytics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/chaos"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/config"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/middleware"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/proxy"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/ratelimit"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/web"
)

// Gateway is the complete HTTP handler. Close it after the server stops.
type Gateway struct {
	http.Handler
	analytics *analytics.Analytics
}

// Close writes pending analytics.
func (g *Gateway) Close() { g.analytics.Close() }

// New builds the gateway.
func New(cfg config.Config, rdb *redis.Client) *Gateway {
	m := metrics.New()
	mux := http.NewServeMux()

	usage := analytics.New(rdb)
	faults := chaos.NewController(m)
	rl := ratelimit.New(rdb, m, ratelimit.Limit{PerMinute: cfg.RatePerMinute, Burst: cfg.RateBurst})

	// Outer to inner: API key check, chaos, rate limiter, backend. Chaos runs
	// before the limiter so that its stats count every accepted caller.
	secured := func(target *url.URL) http.Handler {
		backend := http.MaxBytesHandler(proxy.New(target, cfg.UpstreamTimeout), cfg.MaxBodyBytes)
		return cfg.Tenants.Middleware(
			faults.Middleware(
				rl.Middleware(backend)))
	}

	// Every route is registered here. The route name, not the raw path, labels
	// metrics, so unknown paths cannot create new time series.
	handle := func(route string, h http.Handler) http.Handler {
		labelled := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			info := reqinfo.From(r.Context())
			info.Route = route
			h.ServeHTTP(w, r)
			span := trace.SpanFromContext(r.Context())
			span.SetName(r.Method + " " + route)
			span.SetAttributes(
				attribute.String("http.route", route),
				attribute.String("gateway.tenant", info.TenantID),
				attribute.String("gateway.request_id", info.ID))
		})
		mux.Handle(route, labelled)
		return labelled
	}
	handleTree := func(route string, h http.Handler) {
		mux.Handle(route+"/", handle(route, h))
	}

	handleTree("/users", secured(cfg.UserServiceURL))
	handleTree("/orders", secured(cfg.OrderServiceURL))

	admin := func(h http.HandlerFunc) http.Handler { return adminOnly(cfg.AdminToken, h) }
	backendRoutes := []string{"/users", "/orders"}
	startChaos := admin(faults.StartHandler(backendRoutes, false))
	chaosStatus := admin(faults.StatusHandler)
	if cfg.DemoMode {
		startChaos = publicOr(startChaos, faults.StartHandler(backendRoutes, true))
		chaosStatus = http.HandlerFunc(faults.StatusHandler)
	}
	handle("/admin/chaos", only("POST", startChaos))
	handle("/admin/chaos/recover", only("POST", admin(faults.RecoverHandler)))
	handle("/admin/chaos/status", only("GET", chaosStatus))
	handle("/admin/analytics", only("GET", admin(usage.Handler(cfg.Tenants.Exists))))
	handle("/admin/metrics", only("GET", admin(m.JSONHandler)))
	handle("/metrics", metricsHandler(m.Handler(), cfg.MetricsUsername, cfg.MetricsPassword))

	handle("/demo", only("GET", http.HandlerFunc(web.Demo)))
	handle("/about", only("GET", http.HandlerFunc(web.About)))
	mux.Handle("/{$}", only("GET", http.RedirectHandler("/demo", http.StatusFound)))
	mux.HandleFunc("/", notFound) // keeps the "unmatched" route label
	handle("/health", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	handle("/ready", readyHandler(rdb))

	traced := otelhttp.NewHandler(mux, "gateway",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + reqinfo.From(r.Context()).Route
		}),
		otelhttp.WithFilter(func(r *http.Request) bool {
			switch r.URL.Path {
			case "/health", "/ready", "/metrics":
				return false // polled constantly
			}
			return true
		}))
	handler := middleware.Observe(traced, writeTimeout, func(info *reqinfo.Info, status int, duration time.Duration) {
		if info.TenantID == "" {
			m.Request(info.Route, "unknown", status, duration)
			return
		}
		m.Request(info.Route, info.TenantID, status, duration)
		usage.Record(info.TenantID, info.Route, status, duration)
	})
	return &Gateway{Handler: handler, analytics: usage}
}

// readyHandler reports whether the gateway can serve traffic. /health only
// says that the process is up, so a Redis outage does not cause restarts.
func readyHandler(rdb *redis.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := rdb.Ping(r.Context()).Err(); err != nil {
			slog.Error("not ready", "redis_error", err)
			httpx.Error(w, http.StatusServiceUnavailable, "not_ready", "Redis is not reachable.")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
}
