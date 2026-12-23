package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

const demoKey = "sk_test_123"

// testGateway is a complete gateway on a real port, with a fake Redis and backend.
type testGateway struct {
	*httptest.Server
	t     *testing.T
	redis *miniredis.Miniredis
}

func newTestGateway(t *testing.T, backend http.HandlerFunc, options ...func(*Config)) *testGateway {
	t.Helper()
	if backend == nil {
		backend = func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "backend ok") }
	}
	upstream := httptest.NewServer(backend)
	t.Cleanup(upstream.Close)

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })

	cfg := Config{UserServiceURL: upstream.URL, OrderServiceURL: upstream.URL}
	for _, option := range options {
		option(&cfg)
	}
	server := httptest.NewServer(New(cfg, rdb))
	t.Cleanup(server.Close)
	return &testGateway{Server: server, t: t, redis: mr}
}

// do sends a request. Headers are given as "Name: value".
func (g *testGateway) do(method, path, body string, headers ...string) (*http.Response, string) {
	g.t.Helper()
	req, err := http.NewRequest(method, g.URL+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	for _, h := range headers {
		name, value, _ := strings.Cut(h, ": ")
		req.Header.Set(name, value)
	}
	res, err := g.Client().Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (g *testGateway) get(path string, headers ...string) (*http.Response, string) {
	g.t.Helper()
	return g.do("GET", path, "", headers...)
}

func wantStatus(t *testing.T, res *http.Response, body string, want int) {
	t.Helper()
	if res.StatusCode != want {
		t.Fatalf("%s %s: got status %d, want %d; body: %s", res.Request.Method, res.Request.URL.Path, res.StatusCode, want, body)
	}
}

func TestProxiesAuthenticatedRequest(t *testing.T) {
	g := newTestGateway(t, nil)
	for _, path := range []string{"/users", "/orders"} {
		res, body := g.get(path, "X-API-Key: "+demoKey)
		wantStatus(t, res, body, 200)
		if body != "backend ok" {
			t.Errorf("%s: unexpected body %q", path, body)
		}
	}
	res, body := g.get("/users")
	wantStatus(t, res, body, 401)
	for _, path := range []string{"/health", "/demo", "/about"} {
		res, body := g.get(path)
		wantStatus(t, res, body, 200)
	}
}
