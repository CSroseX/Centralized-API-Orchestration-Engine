// Package reqinfo carries facts about the current request, such as its route,
// between middleware layers. Outer layers can read what inner layers set.
package reqinfo

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Unmatched is the route of requests that match no registered route.
const Unmatched = "unmatched"

// Info belongs to one request and is used only by that request's goroutine.
type Info struct {
	ID       string // unique per request, also sent to the client and the backend
	Route    string // registered route, never the raw path
	TenantID string // empty until the API key is accepted

	stages []stage
	open   time.Time
}

type stage struct {
	name, outcome string
	duration      time.Duration
}

// Begin marks the start of a stage such as the rate limiter. Stages follow each
// other and do not overlap.
func (i *Info) Begin() { i.open = time.Now() }

// End records the stage started by Begin and how it went.
func (i *Info) End(name, outcome string) {
	i.stages = append(i.stages, stage{name, outcome, time.Since(i.open)})
}

// ServerTiming describes the finished stages in the format of the standard
// Server-Timing header, for example: gw-chaos;desc="delayed";dur=2000.1
// Browsers show it in their developer tools. The last stage is where the
// request stopped.
func (i *Info) ServerTiming() string {
	parts := make([]string, len(i.stages))
	for n, s := range i.stages {
		parts[n] = fmt.Sprintf("gw-%s;desc=%q;dur=%.3f", s.name, s.outcome, float64(s.duration.Microseconds())/1000)
	}
	return strings.Join(parts, ", ")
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
