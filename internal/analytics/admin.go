package analytics

import (
	"log/slog"
	"net/http"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

// Handler serves GET /admin/analytics?tenant=ID. The ID must be a known
// tenant, so the parameter can never reach other Redis keys.
func (a *Analytics) Handler(tenantExists func(id string) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.URL.Query().Get("tenant")
		if tenantID == "" {
			httpx.Error(w, http.StatusBadRequest, "tenant_required", "Add ?tenant=ID.")
			return
		}
		if !tenantExists(tenantID) {
			httpx.Error(w, http.StatusNotFound, "unknown_tenant", "No such tenant.")
			return
		}
		stats, err := a.Fetch(r.Context(), tenantID)
		if err != nil {
			slog.Error("analytics read failed", "error", err)
			httpx.Error(w, http.StatusServiceUnavailable, "service_unavailable", "Analytics storage is not reachable.")
			return
		}
		httpx.JSON(w, http.StatusOK, stats)
	}
}
