// Package gateway wires the middleware, routes and admin endpoints together.
package gateway

import (
	"crypto/subtle"
	"log"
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
}

// New builds the complete gateway handler.
func New(cfg Config, rdb *redis.Client) http.Handler {
	m := metrics.New()
	mux := http.NewServeMux()

	analyticsEngine := analytics.NewAnalytics(rdb)
	rl := ratelimit.NewRateLimiter(rdb, 5, time.Minute)

	userHandler, _ := proxy.ProxyHandler(cfg.UserServiceURL)
	orderHandler, _ := proxy.ProxyHandler(cfg.OrderServiceURL)

	// Outer to inner: tenant, analytics, chaos, rate limiter, backend.
	secured := func(backend http.Handler) http.Handler {
		return tenant.ResolutionMiddleware(
			analytics.Middleware(analyticsEngine,
				chaos.Middleware(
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

	handle("/admin/analytics", analytics.Handler(analyticsEngine))
	handle("/admin/chaos", http.HandlerFunc(chaos.ChaosConfigHandler))
	handle("/admin/chaos/recover", http.HandlerFunc(chaos.ChaosRecoverHandler))
	handle("/admin/chaos/status", http.HandlerFunc(chaos.ChaosStatusHandler))
	handle("/admin/chaos/enable", http.HandlerFunc(chaos.EnableHandler))
	handle("/admin/chaos/disable", http.HandlerFunc(chaos.DisableHandler))
	handle("/admin/metrics", http.HandlerFunc(m.JSONHandler))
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

func basicAuth(handler http.Handler, username, password string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()

		userOK := subtle.ConstantTimeCompare([]byte(user), []byte(username)) == 1
		passOK := subtle.ConstantTimeCompare([]byte(pass), []byte(password)) == 1
		if !ok || !userOK || !passOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="metrics"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		handler.ServeHTTP(w, r)
	})
}

// metricsHandler protects the Prometheus endpoint with basic auth. With no
// password configured the endpoint is disabled; there is no default password.
func metricsHandler(handler http.Handler, username, password string) http.Handler {
	if password == "" {
		log.Println("METRICS_PASSWORD is not set: /metrics is disabled")
		return http.NotFoundHandler()
	}
	return basicAuth(handler, username, password)
}
