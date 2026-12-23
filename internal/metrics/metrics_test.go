package metrics

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestJSONSummary(t *testing.T) {
	m := New()
	for i := 0; i < 90; i++ {
		m.Request("/users", "a", 200, 2*time.Millisecond)
	}
	for i := 0; i < 10; i++ {
		m.Request("/users", "a", 503, 2*time.Second)
	}
	m.Request("/users", "a", 429, time.Millisecond)
	m.Dropped("/users", "a")
	m.RateLimited("a")

	rec := httptest.NewRecorder()
	m.JSONHandler(rec, httptest.NewRequest("GET", "/admin/metrics", nil))
	var got struct {
		Requests    map[string]int                `json:"requests_total"`
		Errors      map[string]int                `json:"errors_total"`
		Dropped     map[string]int                `json:"requests_dropped"`
		RateLimited map[string]int                `json:"rate_limit_blocks"`
		Percentiles map[string]map[string]float64 `json:"latency_percentiles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Requests["/users:a:200"] != 90 || got.Requests["/users:a:503"] != 10 {
		t.Errorf("requests: %v", got.Requests)
	}
	if got.Errors["/users:a"] != 10 {
		t.Errorf("errors: %v, want only the 503s", got.Errors)
	}
	if got.Dropped["/users:a"] != 1 || got.RateLimited["a"] != 1 {
		t.Errorf("dropped %v, rate limited %v", got.Dropped, got.RateLimited)
	}
	// Estimates must fall in the bucket holding the real value.
	p := got.Percentiles["/users:a"]
	if p["p50"] < 1 || p["p50"] > 2.5 || p["p99"] < 1000 || p["p99"] > 2500 {
		t.Errorf("percentiles: %v", p)
	}
}
