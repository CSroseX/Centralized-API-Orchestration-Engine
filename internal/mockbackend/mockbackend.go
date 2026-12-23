// Package mockbackend is a stand-in for real services in demos and tests.
package mockbackend

import (
	"net/http"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

// Handler answers every path under /users and /orders.
func Handler() http.Handler {
	mux := http.NewServeMux()
	for _, service := range []string{"users", "orders"} {
		h := func(w http.ResponseWriter, r *http.Request) {
			httpx.JSON(w, http.StatusOK, map[string]string{"service": service, "status": "ok"})
		}
		mux.HandleFunc("/"+service, h)
		mux.HandleFunc("/"+service+"/", h)
	}
	return mux
}
