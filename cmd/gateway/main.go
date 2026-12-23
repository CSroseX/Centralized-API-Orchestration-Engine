package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/config"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/gateway"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tracing"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go startMockService(":9001", "/users", `{"service": "users", "status": "ok"}`)
	go startMockService(":9002", "/orders", `{"service": "orders", "status": "ok"}`)

	flushTraces, err := tracing.Init(ctx, os.Getenv)
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := flushTraces(ctx); err != nil {
			slog.Error("could not flush traces", "error", err)
		}
	}()

	rdb := redis.NewClient(cfg.Redis)
	defer rdb.Close()
	gw := gateway.New(cfg, rdb)
	defer gw.Close()

	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return err
	}
	slog.Info("gateway listening", "port", cfg.Port)
	return gateway.Serve(ctx, listener, gw)
}

func startMockService(addr, path, body string) {
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	})
	if err := http.ListenAndServe(addr, mux); err != nil {
		slog.Error("mock service stopped", "address", addr, "error", err)
	}
}
