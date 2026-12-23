// Package decisionlog records why the gateway allowed, blocked or changed a request.
package decisionlog

import (
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

// DecisionType is the kind of decision.
type DecisionType string

const (
	DecisionAllow DecisionType = "ALLOW"
	DecisionBlock DecisionType = "BLOCK"
	DecisionChaos DecisionType = "CHAOS"
)

// LogDecision writes one structured log line and adds an event to the trace. The tenant and request ID come
// from the gateway's own request info, never from client headers.
func LogDecision(r *http.Request, decision DecisionType, reason string, extra map[string]any) {
	info := reqinfo.From(r.Context())
	attrs := []any{
		"decision", decision,
		"reason", reason,
		"tenant", info.TenantID,
		"route", info.Route,
		"method", r.Method,
		"request_id", info.ID,
	}
	for name, value := range extra {
		attrs = append(attrs, name, value)
	}
	slog.Info("decision", attrs...)
	trace.SpanFromContext(r.Context()).AddEvent(reason,
		trace.WithAttributes(attribute.String("decision", string(decision))))
}
