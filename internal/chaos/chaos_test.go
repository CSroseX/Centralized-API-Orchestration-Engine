package chaos_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/chaos"
)

func TestChaosMiddleware(t *testing.T) {
	tests := []struct {
		name           string
		config         chaos.Config
		requestPath    string
		expectedStatus int
		minDuration    time.Duration
	}{
		{
			name:           "Chaos Disabled Passthrough",
			config:         chaos.Config{Enabled: false},
			requestPath:    "/users",
			expectedStatus: http.StatusOK,
			minDuration:    0,
		},
		{
			name: "Injected Backend Failure (503)",
			config: chaos.Config{
				Enabled:   true,
				ErrorRate: 100,
			},
			requestPath:    "/users",
			expectedStatus: http.StatusServiceUnavailable,
			minDuration:    0,
		},
		{
			name: "Injected Request Drop (504)",
			config: chaos.Config{
				Enabled:  true,
				DropRate: 100,
			},
			requestPath:    "/users",
			expectedStatus: http.StatusGatewayTimeout,
			minDuration:    0,
		},
		{
			name: "Injected Latency Delay",
			config: chaos.Config{
				Enabled: true,
				Delay:   50 * time.Millisecond,
			},
			requestPath:    "/users",
			expectedStatus: http.StatusOK,
			minDuration:    45 * time.Millisecond,
		},
		{
			name: "Route Filtering - Target Route Matches",
			config: chaos.Config{
				Enabled:   true,
				Route:     "/users",
				ErrorRate: 100,
			},
			requestPath:    "/users",
			expectedStatus: http.StatusServiceUnavailable,
			minDuration:    0,
		},
		{
			name: "Route Filtering - Non-Target Route Bypasses Chaos",
			config: chaos.Config{
				Enabled:   true,
				Route:     "/users",
				ErrorRate: 100,
			},
			requestPath:    "/orders",
			expectedStatus: http.StatusOK,
			minDuration:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chaos.Clear()
			chaos.Set(tt.config)
			defer chaos.Clear()

			nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte("OK"))
			})

			handler := chaos.Middleware(nextHandler)
			req := httptest.NewRequest("GET", tt.requestPath, nil)
			rec := httptest.NewRecorder()

			start := time.Now()
			handler.ServeHTTP(rec, req)
			elapsed := time.Since(start)

			if rec.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rec.Code)
			}
			if tt.minDuration > 0 && elapsed < tt.minDuration {
				t.Errorf("expected minimum delay %v, got %v", tt.minDuration, elapsed)
			}
		})
	}
}

func TestChaosAutoRecoveryAndClear(t *testing.T) {
	t.Run("Manual Recovery via Clear", func(t *testing.T) {
		chaos.Set(chaos.Config{
			Enabled:   true,
			ErrorRate: 100,
		})

		req := httptest.NewRequest("GET", "/users", nil)
		rec := httptest.NewRecorder()
		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := chaos.Middleware(nextHandler)

		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 while chaos active, got %d", rec.Code)
		}

		chaos.Clear()

		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, req)
		if rec2.Code != http.StatusOK {
			t.Errorf("expected 200 OK after Clear, got %d", rec2.Code)
		}
	})

	t.Run("Auto-Recovery Timer Expiration", func(t *testing.T) {
		chaos.Clear()
		chaos.AutoRecover()

		chaos.Set(chaos.Config{
			Enabled:   true,
			ErrorRate: 100,
			ExpiresAt: time.Now().Add(500 * time.Millisecond),
		})

		nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		handler := chaos.Middleware(nextHandler)

		// Before expiration
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/users", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 before expiration, got %d", rec.Code)
		}

		// Wait for auto-recovery goroutine ticker to trigger
		time.Sleep(1500 * time.Millisecond)

		// After expiration
		rec2 := httptest.NewRecorder()
		handler.ServeHTTP(rec2, httptest.NewRequest("GET", "/users", nil))
		if rec2.Code != http.StatusOK {
			t.Errorf("expected 200 OK after auto-recovery expiration, got %d", rec2.Code)
		}
	})
}
