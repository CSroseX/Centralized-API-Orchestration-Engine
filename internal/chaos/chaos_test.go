package chaos

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/metrics"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

func serve(c *Controller, route string) (int, time.Duration) {
	r := httptest.NewRequest("GET", route+"/42", nil)
	r = r.WithContext(reqinfo.NewContext(r.Context(), &reqinfo.Info{Route: route}))
	rec := httptest.NewRecorder()
	start := time.Now()
	c.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, r)
	return rec.Code, time.Since(start)
}

func TestMiddleware(t *testing.T) {
	soon := time.Now().Add(time.Minute)
	tests := []struct {
		name     string
		config   Config
		want     int
		minDelay time.Duration
	}{
		{"off", Config{}, 200, 0},
		{"failure", Config{ErrorRate: 100, ExpiresAt: soon}, 503, 0},
		{"drop", Config{DropRate: 100, ExpiresAt: soon}, 504, 0},
		{"delay", Config{Delay: 50 * time.Millisecond, ExpiresAt: soon}, 200, 50 * time.Millisecond},
		{"matching route", Config{Route: "/users", ErrorRate: 100, ExpiresAt: soon}, 503, 0},
		{"other route", Config{Route: "/orders", ErrorRate: 100, ExpiresAt: soon}, 200, 0},
		{"expired", Config{ErrorRate: 100, ExpiresAt: time.Now().Add(-time.Second)}, 200, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewController(metrics.New())
			c.Set(tt.config)
			got, elapsed := serve(c, "/users")
			if got != tt.want || elapsed < tt.minDelay {
				t.Errorf("got %d after %v, want %d after at least %v", got, elapsed, tt.want, tt.minDelay)
			}
		})
	}
}

func TestChaosEndsByItselfAndByClear(t *testing.T) {
	c := NewController(metrics.New())
	c.Set(Config{ErrorRate: 100, ExpiresAt: time.Now().Add(100 * time.Millisecond)})
	if got, _ := serve(c, "/users"); got != 503 {
		t.Fatalf("before expiry: got %d, want 503", got)
	}
	time.Sleep(150 * time.Millisecond)
	if got, _ := serve(c, "/users"); got != 200 {
		t.Errorf("after expiry: got %d, want 200", got)
	}
	c.Set(Config{ErrorRate: 100, ExpiresAt: time.Now().Add(time.Minute)})
	c.Clear()
	if got, _ := serve(c, "/users"); got != 200 {
		t.Errorf("after clear: got %d, want 200", got)
	}
}

func TestPublicChaosWaitsForCooldown(t *testing.T) {
	c := NewController(metrics.New())
	burst := Config{ErrorRate: 100, ExpiresAt: time.Now().Add(20 * time.Second)}
	if wait := c.SetPublic(burst); wait != 0 {
		t.Fatalf("first burst refused for %v", wait)
	}
	if wait := c.SetPublic(burst); wait < 25*time.Second {
		t.Errorf("during a burst: wait %v, want about 30s", wait)
	}
	c.Set(Config{ErrorRate: 100, ExpiresAt: time.Now().Add(-5 * time.Second)})
	if wait := c.SetPublic(burst); wait < 4*time.Second {
		t.Errorf("during cooldown: wait %v, want about 5s", wait)
	}
	c.Set(Config{ErrorRate: 100, ExpiresAt: time.Now().Add(-PublicCooldown - time.Second)})
	if wait := c.SetPublic(burst); wait != 0 {
		t.Errorf("after cooldown: refused for %v", wait)
	}
}

func TestDelayEndsWhenClientLeaves(t *testing.T) {
	c := NewController(metrics.New())
	c.Set(Config{Delay: 10 * time.Second, ExpiresAt: time.Now().Add(time.Minute)})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	c.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request continued after the client left")
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/users", nil).WithContext(ctx))
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("held for %v", elapsed)
	}
}
