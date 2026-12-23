package tenant_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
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
			expectedBody:   "missing_api_key",
			expectedTenant: "",
		},
		{
			name:           "Invalid API Key",
			apiKey:         "invalid_key_999",
			expectedStatus: http.StatusUnauthorized,
			expectedBody:   "invalid_api_key",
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

			handler := tenant.Demo().Middleware(nextHandler)
			req := httptest.NewRequest("GET", "/users", nil)
			if tt.apiKey != "" {
				req.Header.Set("X-API-Key", tt.apiKey)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tt.expectedBody) {
				t.Errorf("expected body %q, got %q", tt.expectedBody, rec.Body.String())
			}
			if resolvedTenant != tt.expectedTenant {
				t.Errorf("expected tenant %q, got %q", tt.expectedTenant, resolvedTenant)
			}
		})
	}
}

func TestParse(t *testing.T) {
	key := strings.Repeat("ab", 32)
	for data, wantErr := range map[string]string{
		`[{"id":"a","key_sha256":"` + key + `","rate_limit_per_minute":7}]`: "",
		`[]`:                             "no tenants",
		`{}`:                             "JSON list",
		`[{"id":"a","key_sha256":"xx"}]`: "key_sha256",
		`[{"key_sha256":"` + key + `"}]`: "unique id",
		`[{"id":"a","key_sha256":"` + key + `"},{"id":"b","key_sha256":"` + key + `"}]`: "same key",
	} {
		store, err := tenant.Parse([]byte(data))
		if wantErr == "" {
			if err != nil || !store.Exists("a") || store.Exists("b") {
				t.Errorf("%s: %v", data, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("%s: got error %v, want %q", data, err, wantErr)
		}
	}
}
