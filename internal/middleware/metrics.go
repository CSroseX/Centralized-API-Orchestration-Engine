package middleware

import (
	"log"
	"net/http"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
)

type statusCapture struct {
	http.ResponseWriter
	statusCode int
}

func (sc *statusCapture) WriteHeader(code int) {
	sc.statusCode = code
	sc.ResponseWriter.WriteHeader(code)
}

// Metrics records the status and duration of every request.
func Metrics(m *metrics.Metrics, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sc := &statusCapture{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(sc, r)

		duration := time.Since(start)
		tenantID := "unknown"
		if t, ok := tenant.FromContext(r.Context()); ok {
			tenantID = t.ID
		}
		m.Request(r.URL.Path, tenantID, sc.statusCode, duration)
		log.Printf("[METRIC] path=%s tenant=%s status=%d duration_ms=%d",
			r.URL.Path, tenantID, sc.statusCode, duration.Milliseconds())
	})
}
