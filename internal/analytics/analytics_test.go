package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestTotalsPerTenantAndRoute(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	a := New(rdb)
	a.Record("a", "/users", 200, 10*time.Millisecond)
	a.Record("a", "/users", 429, 20*time.Millisecond)
	a.Record("a", "/users", 503, 30*time.Millisecond)
	a.Record("a", "/orders", 200, time.Millisecond)
	a.Record("b", "/users", 200, time.Millisecond)
	a.Close()                       // must flush everything
	a.Record("a", "/users", 200, 0) // must not panic

	got, err := a.Fetch(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	want := RouteStats{Requests: 3, ClientErrors: 1, ServerErrors: 1, AvgLatencyMs: 20}
	if len(got) != 2 || got["/users"] != want || got["/orders"].Requests != 1 {
		t.Errorf("got %+v", got)
	}
	if mr.TTL(keyPrefix+"a") != retention {
		t.Errorf("TTL %v, want %v", mr.TTL(keyPrefix+"a"), retention)
	}
}

func TestRecordNeverBlocks(t *testing.T) {
	// Nothing listens here, so every write fails.
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialerRetries: 1})
	defer rdb.Close()
	a := New(rdb)
	start := time.Now()
	for i := 0; i < 3*queueSize; i++ {
		a.Record("a", "/users", 200, time.Millisecond)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("recording took %v with Redis down", elapsed)
	}
}
