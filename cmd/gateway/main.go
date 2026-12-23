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
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/mockbackend"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tracing"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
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

	if cfg.DemoMode {
		for _, addr := range []string{config.DemoUserAddr, config.DemoOrderAddr} {
			if err := startMockBackend(addr); err != nil {
				return err
			}
		}
	}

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

func startMockBackend(addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("mock backend: %w", err)
	}
	go func() {
		err := http.Serve(listener, mockbackend.Handler())
		slog.Error("mock backend stopped", "address", addr, "error", err)
	}()
	return nil
}

// healthcheck lets Docker check the gateway; the image has no shell or curl.
func healthcheck() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	client := http.Client{Timeout: 2 * time.Second}
	res, err := client.Get("http://127.0.0.1:" + port + "/health")
	if err != nil || res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
