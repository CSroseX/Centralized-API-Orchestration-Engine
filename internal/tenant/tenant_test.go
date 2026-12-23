package tenant_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tenant"
)

func TestTenantMiddleware(t *testing.T) {
	tests := []struct {
		name           string
		apiKey         string
		expectedStatus int
		expectedBody   string
		expectedTenant string
	}{
		{
			name:           "Valid API Key Tenant A",
			apiKey:         "sk_test_123",
			expectedStatus: http.StatusOK,
			expectedBody:   "OK",
			expectedTenant: "tenantA",
		},
		{
			name:           "Valid API Key Tenant B",
			apiKey:         "sk_test_456",
			expectedStatus: http.StatusOK,
			expectedBody:   "OK",
			expectedTenant: "tenantB",
		},
		{
			name:           "Missing API Key",
			apiKey:         "",
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "Missing API Key\n",
			expectedTenant: "",
		},
		{
			name:           "Invalid API Key",
			apiKey:         "invalid_key_999",
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "Invalid API Key\n",
			expectedTenant: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resolvedTenant string
			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tn, ok := tenant.FromContext(r.Context()); ok {
					resolvedTenant = tn.ID
				}
				w.WriteHeader(http.StatusOK)
				w.Write([]byte("OK"))
			})

			handler := tenant.Middleware(nextHandler)
			req := httptest.NewRequest("GET", "/users", nil)
			if tt.apiKey != "" {
				req.Header.Set("X-API-Key", tt.apiKey)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rec.Code)
			}
			if rec.Body.String() != tt.expectedBody {
				t.Errorf("expected body %q, got %q", tt.expectedBody, rec.Body.String())
			}
			if resolvedTenant != tt.expectedTenant {
				t.Errorf("expected tenant %q, got %q", tt.expectedTenant, resolvedTenant)
			}
		})
	}
}

func TestResolutionMiddleware(t *testing.T) {
	tests := []struct {
		name           string
		apiKey         string
		expectedTenant string
	}{
		{
			name:           "Resolves valid tenant without blocking non-secured routes",
			apiKey:         "sk_test_123",
			expectedTenant: "tenantA",
		},
		{
			name:           "Ignores invalid key without blocking",
			apiKey:         "invalid_key",
			expectedTenant: "",
		},
		{
			name:           "Handles empty key without blocking",
			apiKey:         "",
			expectedTenant: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resolvedTenant string
			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tn, ok := tenant.FromContext(r.Context()); ok {
					resolvedTenant = tn.ID
				}
				w.WriteHeader(http.StatusOK)
			})

			handler := tenant.ResolutionMiddleware(nextHandler)
			req := httptest.NewRequest("GET", "/health", nil)
			if tt.apiKey != "" {
				req.Header.Set("X-API-Key", tt.apiKey)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Errorf("expected 200 OK, got %d", rec.Code)
			}
			if resolvedTenant != tt.expectedTenant {
				t.Errorf("expected resolved tenant %q, got %q", tt.expectedTenant, resolvedTenant)
			}
		})
	}
}
