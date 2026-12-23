// Package tenant finds out which tenant is calling.
package tenant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/decisionlog"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

// Tenant is one customer of the gateway.
type Tenant struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KeySHA256 string `json:"key_sha256"` // hex; the key itself is never stored
	// Own limits, or 0 for the gateway's default.
	RatePerMinute int `json:"rate_limit_per_minute"`
	RateBurst     int `json:"rate_limit_burst"`
}

// Store looks tenants up by API key. It does not change after creation.
type Store struct {
	byKey map[string]*Tenant
	ids   map[string]bool
}

// Demo returns the two tenants of the public demo. Their keys are printed in
// the README on purpose.
func Demo() *Store {
	store, err := newStore([]Tenant{
		{ID: "tenantA", Name: "Tenant A", KeySHA256: hash("sk_test_123")},
		{ID: "tenantB", Name: "Tenant B", KeySHA256: hash("sk_test_456")},
	})
	if err != nil {
		panic(err)
	}
	return store
}

// Parse reads a JSON list of tenants.
func Parse(data []byte) (*Store, error) {
	var tenants []Tenant
	if err := json.Unmarshal(data, &tenants); err != nil {
		return nil, fmt.Errorf("must be a JSON list of tenants: %w", err)
	}
	return newStore(tenants)
}

func newStore(tenants []Tenant) (*Store, error) {
	if len(tenants) == 0 {
		return nil, errors.New("has no tenants")
	}
	s := &Store{byKey: map[string]*Tenant{}, ids: map[string]bool{}}
	for i := range tenants {
		t := &tenants[i]
		key, err := hex.DecodeString(t.KeySHA256)
		switch {
		case t.ID == "" || s.ids[t.ID]:
			return nil, fmt.Errorf("tenant %d needs a unique id", i+1)
		case err != nil || len(key) != sha256.Size:
			return nil, fmt.Errorf("tenant %q needs key_sha256, the 64 character SHA-256 of its key", t.ID)
		case s.byKey[string(key)] != nil:
			return nil, fmt.Errorf("tenant %q has the same key as another tenant", t.ID)
		case t.RatePerMinute < 0 || t.RateBurst < 0:
			return nil, fmt.Errorf("tenant %q has a negative limit", t.ID)
		}
		s.byKey[string(key)] = t
		s.ids[t.ID] = true
	}
	return s, nil
}

func hash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Exists reports whether a tenant has this ID.
func (s *Store) Exists(id string) bool { return s.ids[id] }

type contextKey struct{}

// WithContext attaches the tenant to the request context.
func WithContext(ctx context.Context, t *Tenant) context.Context {
	reqinfo.From(ctx).TenantID = t.ID
	return context.WithValue(ctx, contextKey{}, t)
}

// FromContext returns the tenant attached by Middleware.
func FromContext(ctx context.Context) (*Tenant, bool) {
	t, ok := ctx.Value(contextKey{}).(*Tenant)
	return t, ok
}

// Middleware rejects requests without a valid API key.
func (s *Store) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := reqinfo.From(r.Context())
		info.Begin()
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			info.End("auth", "missing")
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Missing API key", nil)
			httpx.Error(w, http.StatusUnauthorized, "missing_api_key", "Send your API key in the X-API-Key header.")
			return
		}
		sum := sha256.Sum256([]byte(apiKey))
		t := s.byKey[string(sum[:])]
		if t == nil {
			info.End("auth", "invalid")
			decisionlog.LogDecision(r, decisionlog.DecisionBlock, "Invalid API key", nil)
			httpx.Error(w, http.StatusUnauthorized, "invalid_api_key", "This API key is not valid.")
			return
		}
		r = r.WithContext(WithContext(r.Context(), t))
		info.End("auth", "ok")
		next.ServeHTTP(w, r)
	})
}
