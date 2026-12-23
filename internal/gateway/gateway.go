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
	mux.Handle("/metrics", metricsHandler(m.Handler(), cfg.MetricsUsername, cfg.MetricsPassword))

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

	router := proxy.NewRouter()
	router.AddRoute("/users", secured(userHandler))
	router.AddRoute("/orders", secured(orderHandler))
	router.AddRoute("/admin/analytics", analytics.Handler(analyticsEngine))

	mux.Handle("/", middleware.Logging(
		tenant.ResolutionMiddleware(
			middleware.Metrics(m,
				middleware.Tracing(router)))))

	mux.HandleFunc("/admin/chaos", chaos.ChaosConfigHandler)
	mux.HandleFunc("/admin/chaos/recover", chaos.ChaosRecoverHandler)
	mux.HandleFunc("/admin/chaos/status", chaos.ChaosStatusHandler)
	mux.HandleFunc("/admin/chaos/enable", chaos.EnableHandler)
	mux.HandleFunc("/admin/chaos/disable", chaos.DisableHandler)
	mux.HandleFunc("/admin/metrics", m.JSONHandler)

	mux.HandleFunc("/demo", web.Demo)
	mux.HandleFunc("/about", web.About)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})
	return mux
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
