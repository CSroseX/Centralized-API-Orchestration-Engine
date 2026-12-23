package gateway

import (
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// adminOnly lets through requests that carry the admin token. With no token
// configured the endpoint is disabled; there is no default token.
func adminOnly(token string, next http.Handler) http.Handler {
	if token == "" {
		return http.HandlerFunc(notFound)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !equal(got, token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="admin"`)
			httpx.Error(w, http.StatusUnauthorized, "admin_token_required", "This endpoint needs a valid admin token.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// publicOr sends anonymous requests to public and requests with credentials to admin.
func publicOr(admin, public http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			public.ServeHTTP(w, r)
			return
		}
		admin.ServeHTTP(w, r)
	})
}

// notFound answers unknown paths and disabled endpoints alike.
func notFound(w http.ResponseWriter, _ *http.Request) {
	httpx.Error(w, http.StatusNotFound, "not_found", "There is nothing at this address.")
}

// only rejects other HTTP methods. GET includes HEAD, which link previews and
// uptime checks send.
func only(method string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method && !(method == http.MethodGet && r.Method == http.MethodHead) {
			w.Header().Set("Allow", method)
			httpx.Error(w, http.StatusMethodNotAllowed, "method_not_allowed", "Use "+method+".")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// metricsHandler protects the Prometheus endpoint with basic auth. With no
// password configured the endpoint is disabled; there is no default password.
func metricsHandler(next http.Handler, username, password string) http.Handler {
	if password == "" {
		slog.Info("METRICS_PASSWORD is not set: /metrics is disabled")
		return http.HandlerFunc(notFound)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || !equal(user, username) || !equal(pass, password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="metrics"`)
			httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}
