package main

import (
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/gateway"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/observability"
)

func main() {
	go startMockService(":9001", "/users", `{"service": "users", "status": "ok"}`)
	go startMockService(":9002", "/orders", `{"service": "orders", "status": "ok"}`)

	shutdown := observability.InitTracer("api-gateway")
	defer shutdown()

	redisAddr := getEnv("REDIS_URL", "localhost:6379")
	var rdb *redis.Client
	if strings.HasPrefix(redisAddr, "redis://") {
		opt, err := redis.ParseURL(redisAddr)
		if err != nil {
			log.Fatalf("invalid REDIS_URL: %v", err)
		}
		rdb = redis.NewClient(opt)
	} else {
		rdb = redis.NewClient(&redis.Options{Addr: redisAddr})
	}

	handler := gateway.New(gateway.Config{
		UserServiceURL:  getEnv("USER_SERVICE_URL", "http://localhost:9001"),
		OrderServiceURL: getEnv("ORDER_SERVICE_URL", "http://localhost:9002"),
		MetricsUsername: getEnv("METRICS_USERNAME", "grafana"),
		MetricsPassword: os.Getenv("METRICS_PASSWORD"),
		AdminToken:      os.Getenv("ADMIN_TOKEN"),
		PublicChaos:     os.Getenv("DEMO_MODE") == "true",
	}, rdb)

	port := getEnv("PORT", "8080")
	log.Printf("API gateway listening on port %s", port)
	log.Fatal(http.ListenAndServe(":"+port, handler))
}

// getEnv retrieves environment variable or returns default
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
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
