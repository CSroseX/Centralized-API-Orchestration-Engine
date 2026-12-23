package analytics

import (
	"encoding/json"
	"net/http"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

func Handler(a *Analytics) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tenantID := r.URL.Query().Get("tenant")
		if tenantID == "" {
			http.Error(w, "tenant query missing", http.StatusBadRequest)
			return
		}

		data, err := a.FetchTenantAnalytics(tenantID)
		if err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "service_unavailable", "Analytics storage is not reachable.")
			return
		}
		json.NewEncoder(w).Encode(data)
	}
}
