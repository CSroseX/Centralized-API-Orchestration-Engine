// Package middleware holds the layers that wrap every request.
package middleware

import (
	"crypto/rand"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// requestID keeps a reasonable ID from the client, so a request can be
// followed across systems, and creates one otherwise.
func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-ID"); validRequestID.MatchString(id) {
		return id
	}
	return rand.Text()
}

// Observe is the outermost layer. It creates the request info, writes the
// access log and calls done once for every finished request.
func Observe(next http.Handler, writeTimeout time.Duration, done func(info *reqinfo.Info, status int, duration time.Duration)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &reqinfo.Info{ID: requestID(r), Route: reqinfo.Unmatched}
		w.Header().Set("X-Request-ID", info.ID)
		rec := httpx.NewRecorder(w, writeTimeout, func(h http.Header) {
			if timing := info.ServerTiming(); timing != "" {
				h.Add("Server-Timing", timing)
			}
		})

		// Deferred, because the reverse proxy panics to abort a response when a
		// backend fails half way. net/http handles that panic.
		defer func() {
			status := rec.Status()
			if status == 0 {
				status = http.StatusInternalServerError // the handler panicked
			}
			duration := time.Since(start)
			done(info, status, duration)
			slog.Info("request", "method", r.Method, "path", r.URL.Path, "status", status, "route", info.Route,
				"tenant", info.TenantID, "duration_ms", float64(duration.Microseconds())/1000, "request_id", info.ID)
		}()
		next.ServeHTTP(rec, r.WithContext(reqinfo.NewContext(r.Context(), info)))
		if rec.Status() == 0 {
			rec.WriteHeader(http.StatusOK)
		}
		rec.ExtendDeadline() // for what net/http still has to flush
	})
}
