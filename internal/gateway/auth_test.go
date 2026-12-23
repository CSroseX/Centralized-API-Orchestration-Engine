package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
)

func TestMetricsHandler(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		sendAuth   bool
		user, pass string
		want       int
	}{
		{"no password configured disables endpoint", "", true, "grafana", "", http.StatusNotFound},
		{"missing credentials", "test-only", false, "", "", http.StatusUnauthorized},
		{"wrong password", "test-only", true, "grafana", "wrong", http.StatusUnauthorized},
		{"wrong username", "test-only", true, "other", "test-only", http.StatusUnauthorized},
		{"correct credentials", "test-only", true, "grafana", "test-only", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/metrics", nil)
			if tt.sendAuth {
				req.SetBasicAuth(tt.user, tt.pass)
			}
			rec := httptest.NewRecorder()
			metricsHandler(metrics.New().Handler(), "grafana", tt.configured).ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("expected status %d, got %d", tt.want, rec.Code)
			}
		})
	}
}
