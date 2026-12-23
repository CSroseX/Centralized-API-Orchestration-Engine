package main

import (
	"log"
	"net/http"
	"os"

	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/config"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/gateway"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/observability"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		log.Fatalf("invalid configuration:\n%v", err)
	}

	go startMockService(":9001", "/users", `{"service": "users", "status": "ok"}`)
	go startMockService(":9002", "/orders", `{"service": "orders", "status": "ok"}`)

	shutdown := observability.InitTracer("api-gateway")
	defer shutdown()

	handler := gateway.New(cfg, redis.NewClient(cfg.Redis))
	log.Printf("API gateway listening on port %s", cfg.Port)
	log.Fatal(http.ListenAndServe(":"+cfg.Port, handler))
}

func startMockService(addr, path, body string) {
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	})
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Printf("mock service on %s: %v", addr, err)
	}
}
