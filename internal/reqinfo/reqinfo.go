// Package reqinfo carries facts about the current request, such as its route,
// between middleware layers. Outer layers can read what inner layers set.
package reqinfo

import "context"

// Unmatched is the route of requests that match no registered route.
const Unmatched = "unmatched"

// Info belongs to one request and is used only by that request's goroutine.
type Info struct {
	ID       string // unique per request, also sent to the client and the backend
	Route    string // registered route, never the raw path
	TenantID string // empty until the API key is accepted
}

type contextKey struct{}

// NewContext attaches info to ctx.
func NewContext(ctx context.Context, info *Info) context.Context {
	return context.WithValue(ctx, contextKey{}, info)
}

// From returns the request's info. It never returns nil.
func From(ctx context.Context) *Info {
	if info, ok := ctx.Value(contextKey{}).(*Info); ok {
		return info
	}
	return &Info{Route: Unmatched}
}
