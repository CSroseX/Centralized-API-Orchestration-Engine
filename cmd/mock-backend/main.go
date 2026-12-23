// Command mock-backend stands in for the user and order services.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/mockbackend"
)

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":9001"
	}
	server := &http.Server{Addr: addr, Handler: mockbackend.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("mock backend listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}
