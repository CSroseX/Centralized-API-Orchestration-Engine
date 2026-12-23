// Package gateway wires the middleware, routes and admin endpoints together.
package gateway

import (
	"net/http"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/analytics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/chaos"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/middleware"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/proxy"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/ratelimit"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/web"
)

// Config holds everything needed to build the gateway handler.
type Config struct {
	UserServiceURL  string
	OrderServiceURL string
	MetricsUsername string
	MetricsPassword string
	AdminToken      string // empty disables the admin endpoints
	PublicChaos     bool   // let anonymous visitors start short chaos bursts
}

// New builds the complete gateway handler.
func New(cfg Config, rdb *redis.Client) http.Handler {
	m := metrics.New()
	mux := http.NewServeMux()

	analyticsEngine := analytics.NewAnalytics(rdb)
	faults := chaos.NewController()
	rl := ratelimit.NewRateLimiter(rdb, 5, time.Minute)

	userHandler, _ := proxy.ProxyHandler(cfg.UserServiceURL)
	orderHandler, _ := proxy.ProxyHandler(cfg.OrderServiceURL)

	// Outer to inner: tenant, analytics, chaos, rate limiter, backend.
	secured := func(backend http.Handler) http.Handler {
		return tenant.ResolutionMiddleware(
			analytics.Middleware(analyticsEngine,
				faults.Middleware(
					rl.Middleware(backend))))
	}

	// Every route is registered here. The route name, not the raw path, labels
	// metrics, so unknown paths cannot create new time series.
	handle := func(route string, h http.Handler) http.Handler {
		labelled := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqinfo.From(r.Context()).Route = route
			h.ServeHTTP(w, r)
		})
		mux.Handle(route, labelled)
		return labelled
	}
	handleTree := func(route string, h http.Handler) {
		mux.Handle(route+"/", handle(route, h))
	}

	handleTree("/users", secured(userHandler))
	handleTree("/orders", secured(orderHandler))

	admin := func(h http.HandlerFunc) http.Handler { return adminOnly(cfg.AdminToken, h) }
	backendRoutes := []string{"/users", "/orders"}
	startChaos := admin(faults.StartHandler(backendRoutes, false))
	chaosStatus := admin(faults.StatusHandler)
	if cfg.PublicChaos {
		startChaos = publicOr(startChaos, faults.StartHandler(backendRoutes, true))
		chaosStatus = http.HandlerFunc(faults.StatusHandler)
	}
	handle("/admin/chaos", only("POST", startChaos))
	handle("/admin/chaos/recover", only("POST", admin(faults.RecoverHandler)))
	handle("/admin/chaos/status", only("GET", chaosStatus))
	handle("/admin/analytics", only("GET", admin(analytics.Handler(analyticsEngine))))
	handle("/admin/metrics", only("GET", admin(m.JSONHandler)))
	handle("/metrics", metricsHandler(m.Handler(), cfg.MetricsUsername, cfg.MetricsPassword))

	handle("/demo", http.HandlerFunc(web.Demo))
	handle("/about", http.HandlerFunc(web.About))
	handle("/health", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))

	return middleware.Logging(
		tenant.ResolutionMiddleware(
			middleware.Metrics(m,
				middleware.Tracing(mux))))
}
