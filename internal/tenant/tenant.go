package tenant

import (
	"context"
	"net/http"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

// key type for context
type contextKey string

const tenantKey contextKey = "tenant"

// Tenant represents a simple tenant model
type Tenant struct {
	ID   string
	Name string
}

// Mock tenant DB (replace with real DB later)
var tenants = map[string]Tenant{
	"sk_test_123": {ID: "tenantA", Name: "Tenant A"},
	"sk_test_456": {ID: "tenantB", Name: "Tenant B"},
}

// WithContext attaches tenant to request context
func WithContext(ctx context.Context, t *Tenant) context.Context {
	reqinfo.From(ctx).TenantID = t.ID
	return context.WithValue(ctx, tenantKey, t)
}

// FromContext returns tenant from request context
func FromContext(ctx context.Context) (*Tenant, bool) {
	t, ok := ctx.Value(tenantKey).(*Tenant)
	return t, ok
}

// Exists reports whether a tenant has this ID.
func Exists(id string) bool {
	for _, t := range tenants {
		if t.ID == id {
			return true
		}
	}
	return false
}

// Middleware rejects requests without a valid API key.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := reqinfo.From(r.Context())
		info.Begin()
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			info.End("auth", "missing")
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Missing API Key", nil)
			httpx.Error(w, http.StatusUnauthorized, "missing_api_key", "Send your API key in the X-API-Key header.")
			return
		}

		tenant, ok := tenants[apiKey]
		if !ok {
			info.End("auth", "invalid")
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Invalid API Key", nil)
			httpx.Error(w, http.StatusUnauthorized, "invalid_api_key", "This API key is not valid.")
			return
		}

		// attach tenant to context
		ctx := WithContext(r.Context(), &tenant)
		r = r.WithContext(ctx)

		decisionlog.LogDecision(r, decisionlog.DecisionAllow, "API Key valid", nil)

		info.End("auth", "ok")
		next.ServeHTTP(w, r)
	})
}
