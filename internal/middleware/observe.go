// Package middleware holds the layers that wrap every request.
package middleware

import (
	"log"
	"net/http"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

// Observe is the outermost layer. It creates the request info, writes the
// access log and calls done once for every finished request.
func Observe(next http.Handler, writeTimeout time.Duration, done func(info *reqinfo.Info, status int, duration time.Duration)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &reqinfo.Info{Route: reqinfo.Unmatched}
		rec := httpx.NewRecorder(w, writeTimeout)

		// Deferred, because the reverse proxy panics to abort a response when a
		// backend fails half way. net/http handles that panic.
		finished := false
		defer func() {
			status := rec.Status()
			if status == 0 {
				status = http.StatusOK
				if !finished {
					status = http.StatusInternalServerError
				}
			}
			duration := time.Since(start)
			done(info, status, duration)
			log.Printf("%s %s status=%d route=%s tenant=%s duration_ms=%d",
				r.Method, r.URL.Path, status, info.Route, info.TenantID, duration.Milliseconds())
		}()
		next.ServeHTTP(rec, r.WithContext(reqinfo.NewContext(r.Context(), info)))
		finished = true
		rec.ExtendDeadline() // for what net/http still has to flush
	})
}
