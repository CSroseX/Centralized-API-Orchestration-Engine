package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/config"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/tracing"
)

const (
	demoKey   = "sk_test_123"
	keyA      = "X-API-Key: " + demoKey
	adminAuth = "Authorization: Bearer test-admin-token"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler)) // keep test output readable
	os.Exit(m.Run())
}

// testGateway is a complete gateway on a real port, with a fake Redis and backend.
type testGateway struct {
	*httptest.Server
	t     *testing.T
	redis *miniredis.Miniredis
}

func newTestGateway(t *testing.T, backend http.HandlerFunc, options ...func(*config.Config)) *testGateway {
	t.Helper()
	if backend == nil {
		backend = func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "backend ok") }
	}
	upstream := httptest.NewServer(backend)
	t.Cleanup(upstream.Close)

	mr := miniredis.RunT(t)
	cfg, err := config.Load(func(name string) string {
		return map[string]string{
			"REDIS_URL":         mr.Addr(),
			"USER_SERVICE_URL":  upstream.URL,
			"ORDER_SERVICE_URL": upstream.URL,
			"ADMIN_TOKEN":       "test-admin-token",
			"DEMO_MODE":         "true",
		}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(cfg.Redis)
	t.Cleanup(func() { rdb.Close() })

	cfg.DemoMode = false // on only while loading, for the demo tenants
	for _, option := range options {
		option(&cfg)
	}
	handler := New(cfg, rdb)
	t.Cleanup(handler.Close)
	server := httptest.NewServer(handler)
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

// Reading metrics while requests are recorded used to crash the process.
func TestAdminMetricsDuringTraffic(t *testing.T) {
	g := newTestGateway(t, nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if i%2 == 0 {
					g.get("/admin/metrics", adminAuth)
				} else {
					g.get(fmt.Sprintf("/users/%d-%d", i, j), keyA)
				}
			}
		}()
	}
	wg.Wait()
}

func TestUnknownPathsShareOneMetricLabel(t *testing.T) {
	g := newTestGateway(t, nil)
	g.get("/no-such-page-1")
	g.get("/users/some-user-id", keyA)
	_, body := g.get("/admin/metrics", adminAuth)
	for _, path := range []string{"no-such-page", "some-user-id"} {
		if strings.Contains(body, path) {
			t.Errorf("raw path %q used as a metric label", path)
		}
	}
	if !strings.Contains(body, "unmatched") {
		t.Error("unknown path not counted as unmatched")
	}
}

func TestSimilarPathsAreNotRouted(t *testing.T) {
	g := newTestGateway(t, nil)
	for path, want := range map[string]int{"/usersfoo": 404, "/users/1": 200, "/users": 200} {
		if res, _ := g.get(path, keyA); res.StatusCode != want {
			t.Errorf("%s: got %d, want %d", path, res.StatusCode, want)
		}
	}
}

func TestAdminEndpointsNeedToken(t *testing.T) {
	g := newTestGateway(t, nil)
	for _, e := range []string{"POST /admin/chaos", "POST /admin/chaos/recover", "GET /admin/analytics?tenant=tenantA", "GET /admin/metrics"} {
		method, path, _ := strings.Cut(e, " ")
		for _, auth := range []string{"X-None: 1", "Authorization: Bearer wrong"} {
			res, _ := g.do(method, path, `{"fail_backend":true,"duration_sec":5}`, auth)
			if res.StatusCode != 401 {
				t.Errorf("%s with %q: got %d, want 401", e, auth, res.StatusCode)
			}
		}
	}
}

func TestChaosInputIsValidated(t *testing.T) {
	g := newTestGateway(t, nil)
	for _, body := range []string{
		`{"drop_percent":500,"duration_sec":5}`,
		`{"slow_ms":-5,"duration_sec":5}`,
		`{"slow_ms":99999999,"duration_sec":5}`,
		`{"fail_backend":true}`,
		`{"fail_backend":true,"duration_sec":999999}`,
		`{"fail_backend":true,"duration_sec":5,"route":"/nope"}`,
		`{"duration_sec":5}`,
		`{"typo":1,"fail_backend":true,"duration_sec":5}`,
		``,
	} {
		res, _ := g.do("POST", "/admin/chaos", body, adminAuth)
		if res.StatusCode != 400 {
			t.Errorf("%s: got %d, want 400", body, res.StatusCode)
		}
	}
}

func TestAdminEndpointsAreOffWithoutToken(t *testing.T) {
	g := newTestGateway(t, nil, func(c *config.Config) { c.AdminToken = "" })
	for _, auth := range []string{"Authorization: Bearer ", "Authorization: Bearer x", "X-None: 1"} {
		res, body := g.get("/admin/metrics", auth)
		wantStatus(t, res, body, 404)
	}
}

func TestUnknownAndDisabledPathsAnswerJSON(t *testing.T) {
	g := newTestGateway(t, nil, func(c *config.Config) { c.AdminToken = "" })
	for _, path := range []string{"/nope", "/usersfoo", "/admin/metrics", "/metrics"} {
		res, body := g.get(path)
		wantStatus(t, res, body, 404)
		var e struct{ Error, Message string }
		if err := json.Unmarshal([]byte(body), &e); err != nil || e.Error != "not_found" || e.Message == "" {
			t.Errorf("%s: got %q, want a JSON error", path, body)
		}
	}
}

func TestRootRedirectsToDemo(t *testing.T) {
	g := newTestGateway(t, nil)
	res, body := g.get("/")
	wantStatus(t, res, body, 200)
	if res.Request.URL.Path != "/demo" {
		t.Errorf("/ led to %s, want /demo", res.Request.URL.Path)
	}
}

func TestPagesAnswerHead(t *testing.T) {
	g := newTestGateway(t, nil)
	for _, path := range []string{"/", "/demo", "/about"} {
		res, body := g.do("HEAD", path, "")
		wantStatus(t, res, body, 200)
		res, body = g.do("POST", path, "")
		wantStatus(t, res, body, 405)
	}
}

func TestPublicChaosIsCapped(t *testing.T) {
	g := newTestGateway(t, nil, func(c *config.Config) { c.DemoMode = true })
	for _, body := range []string{
		`{"fail_backend":true,"duration_sec":21}`,
		`{"slow_ms":3001,"duration_sec":5}`,
	} {
		res, got := g.do("POST", "/admin/chaos", body)
		wantStatus(t, res, got, 400)
	}
	const burst = `{"fail_backend":true,"duration_sec":20}`
	res, body := g.do("POST", "/admin/chaos", burst)
	wantStatus(t, res, body, 200)
	res, body = g.do("POST", "/admin/chaos", burst)
	wantStatus(t, res, body, 409)
	if res.Header.Get("Retry-After") == "" {
		t.Error("409 without Retry-After")
	}
	res, body = g.get("/admin/chaos/status")
	wantStatus(t, res, body, 200)

	// Visitors get nothing else, and a wrong token is not treated as a visitor.
	res, body = g.do("POST", "/admin/chaos/recover", "")
	wantStatus(t, res, body, 401)
	res, body = g.do("POST", "/admin/chaos", burst, "Authorization: Bearer wrong")
	wantStatus(t, res, body, 401)
	// An admin can override a running burst.
	res, body = g.do("POST", "/admin/chaos", burst, adminAuth)
	wantStatus(t, res, body, 200)
}

func TestRedisDownReturnsFast503(t *testing.T) {
	g := newTestGateway(t, nil)
	g.redis.Close()
	start := time.Now()
	res, body := g.get("/users", keyA)
	if res.StatusCode != 503 || time.Since(start) > 2*time.Second {
		t.Errorf("got %d %q after %v, want 503 within 2s", res.StatusCode, body, time.Since(start))
	}
	if res, _ := g.get("/ready"); res.StatusCode != 503 {
		t.Errorf("/ready: got %d, want 503", res.StatusCode)
	}
	if res, _ := g.get("/health"); res.StatusCode != 200 {
		t.Errorf("/health: got %d, want 200", res.StatusCode)
	}
	if res, _ := g.get("/admin/analytics?tenant=tenantA", adminAuth); res.StatusCode != 503 {
		t.Errorf("/admin/analytics: got %d, want 503", res.StatusCode)
	}
}

func TestServerSentEventsAreNotBuffered(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		<-release
	})
	got := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest("GET", g.URL+"/users", nil)
		req.Header.Set("X-API-Key", demoKey)
		res, err := g.Client().Do(req)
		if err != nil {
			return
		}
		line, _ := bufio.NewReader(res.Body).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if line != "data: first\n" {
			t.Errorf("got %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Error("first event did not arrive while the backend was still streaming")
	}
}

// A WebSocket starts as an HTTP upgrade, after which both sides use the raw connection.
func TestConnectionUpgradesPassThrough(t *testing.T) {
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		rw.Flush()
		line, _ := rw.ReadString('\n')
		rw.WriteString("echo " + line)
		rw.Flush()
	})
	conn, err := net.Dial("tcp", g.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "GET /users HTTP/1.1\r\nHost: x\r\n%s\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n", keyA)
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, nil)
	if err != nil || res.StatusCode != 101 {
		t.Fatalf("upgrade failed: %v %v", res, err)
	}
	fmt.Fprint(conn, "hello\n")
	if line, err := reader.ReadString('\n'); line != "echo hello\n" {
		t.Errorf("got %q, %v", line, err)
	}
}

func TestAnalyticsIsLimitedToOneTenant(t *testing.T) {
	g := newTestGateway(t, nil)
	g.get("/users", keyA)
	time.Sleep(100 * time.Millisecond)
	res, body := g.get("/admin/analytics?tenant=*", adminAuth)
	if res.StatusCode != 404 {
		t.Errorf("tenant=*: got %d %s, want 404", res.StatusCode, body)
	}
	res, body = g.get("/admin/analytics?tenant=tenantA", adminAuth)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") || !strings.Contains(body, `"/users"`) {
		t.Errorf("content type %q, body %s", res.Header.Get("Content-Type"), body)
	}
	for _, key := range g.redis.Keys() {
		if strings.HasPrefix(key, "analytics:") && g.redis.TTL(key) == 0 {
			t.Errorf("%s never expires", key)
		}
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func TestDecisionLogTenantCannotBeSpoofed(t *testing.T) {
	var logs lockedBuffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	g := newTestGateway(t, nil)
	g.get("/users", keyA, "X-Tenant-ID: victim-corp")
	g.get("/users", "X-Tenant-ID: victim-corp")
	time.Sleep(50 * time.Millisecond)
	logs.mu.Lock()
	defer logs.mu.Unlock()
	if strings.Contains(logs.String(), "victim-corp") {
		t.Error("client header logged as the tenant")
	}
	if !strings.Contains(logs.String(), `"tenant":"tenantA"`) {
		t.Error("real tenant not logged")
	}
}

func TestRequestID(t *testing.T) {
	var atBackend string
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) { atBackend = r.Header.Get("X-Request-ID") })
	for sent, keep := range map[string]bool{"": false, "abc-123": true, "bad id with spaces": false} {
		res, _ := g.get("/users", keyA, "X-Request-ID: "+sent)
		got := res.Header.Get("X-Request-ID")
		if got == "" || got != atBackend || (got == sent) != keep {
			t.Errorf("sent %q: client got %q, backend got %q", sent, got, atBackend)
		}
	}
}

func TestHeadersSentToBackend(t *testing.T) {
	var got http.Header
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() })
	g.get("/users", keyA, "X-Tenant-ID: victim-corp", "X-Forwarded-For: 6.6.6.6")
	if got.Get("X-API-Key") != "" {
		t.Error("API key forwarded")
	}
	if got.Get("X-Tenant-ID") != "tenantA" {
		t.Errorf("tenant header %q", got.Get("X-Tenant-ID"))
	}
	if strings.Contains(got.Get("X-Forwarded-For"), "6.6.6.6") {
		t.Errorf("client-sent X-Forwarded-For kept: %q", got.Get("X-Forwarded-For"))
	}
}

func TestDropsAndRateLimitsAreCounted(t *testing.T) {
	g := newTestGateway(t, nil)
	g.do("POST", "/admin/chaos", `{"drop_percent":100,"duration_sec":5}`, adminAuth)
	g.get("/users", keyA)
	g.do("POST", "/admin/chaos/recover", "", adminAuth)
	limited := false
	for i := 0; i < 200 && !limited; i++ {
		res, _ := g.get("/users", keyA)
		limited = res.StatusCode == 429
	}
	_, body := g.get("/admin/metrics", adminAuth)
	var m map[string]map[string]any
	json.Unmarshal([]byte(body), &m)
	if len(m["requests_dropped"]) == 0 || len(m["rate_limit_blocks"]) == 0 {
		t.Errorf("dropped=%v rate limited=%v, want both recorded", m["requests_dropped"], m["rate_limit_blocks"])
	}
}

func TestChaosRunsAfterAPIKeyCheck(t *testing.T) {
	g := newTestGateway(t, nil)
	g.do("POST", "/admin/chaos", `{"drop_percent":100,"duration_sec":5}`, adminAuth)
	if res, _ := g.get("/users"); res.StatusCode != 401 {
		t.Errorf("no key during chaos: got %d, want 401", res.StatusCode)
	}
	if res, _ := g.get("/users", "X-API-Key: wrong"); res.StatusCode != 401 {
		t.Errorf("wrong key during chaos: got %d, want 401", res.StatusCode)
	}
	if res, _ := g.get("/users", keyA); res.StatusCode != 504 {
		t.Errorf("valid key during chaos: got %d, want 504", res.StatusCode)
	}
}

func TestDefaultLimitAndHeaders(t *testing.T) {
	g := newTestGateway(t, nil)
	ok := 0
	for {
		res, _ := g.get("/users", keyA)
		if res.StatusCode == 200 {
			ok++
			continue
		}
		if res.StatusCode != 429 || res.Header.Get("Retry-After") == "" || res.Header.Get("X-RateLimit-Limit") != "100" || res.Header.Get("X-RateLimit-Remaining") != "0" {
			t.Errorf("status %d, headers %v", res.StatusCode, res.Header)
		}
		break
	}
	// A slow test run can refill a token or two.
	if ok < 100 || ok > 105 {
		t.Errorf("allowed %d requests, want 100", ok)
	}
}

func TestTraceReachesBackendAndNamesRoute(t *testing.T) {
	flush, err := tracing.Init(context.Background(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	defer flush(context.Background())
	spans := tracetest.NewInMemoryExporter()
	otel.GetTracerProvider().(*sdktrace.TracerProvider).RegisterSpanProcessor(sdktrace.NewSimpleSpanProcessor(spans))

	var atBackend string
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) { atBackend = r.Header.Get("Traceparent") })
	const traceID = "0af7651916cd43dd8448eb211c80319c"
	g.get("/users/42", keyA, "Traceparent: 00-"+traceID+"-b7ad6b7169203331-01")
	if !strings.Contains(atBackend, traceID) {
		t.Errorf("backend got traceparent %q, want the client's trace", atBackend)
	}
	g.Close() // waits until the server span has ended

	var server *tracetest.SpanStub
	for _, span := range spans.GetSpans() {
		if span.SpanKind == trace.SpanKindServer {
			server = &span
		}
	}
	if server == nil || server.Name != "GET /users" || len(server.Events) == 0 {
		t.Fatalf("unexpected server span: %+v", server)
	}
	if !slices.Contains(server.Attributes, attribute.String("gateway.tenant", "tenantA")) {
		t.Errorf("no tenant on span: %v", server.Attributes)
	}
}

// The demo page draws each request's path from this header.
func TestServerTimingShowsWhereRequestStopped(t *testing.T) {
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "from-backend")
	}, func(c *config.Config) { c.RateBurst = 2 })
	stages := func(headers ...string) string {
		res, _ := g.get("/users", headers...)
		if ids := res.Header.Values("X-Request-ID"); len(ids) != 1 || ids[0] == "from-backend" {
			t.Errorf("request IDs: %v", ids)
		}
		return regexp.MustCompile(`gw-|;desc=|;dur=[0-9.]+|"`).ReplaceAllStringFunc(res.Header.Get("Server-Timing"), func(s string) string {
			if s == ";desc=" {
				return ":"
			}
			return ""
		})
	}
	expect := func(name, want string, headers ...string) {
		t.Helper()
		if got := stages(headers...); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	chaos := func(body string) { g.do("POST", "/admin/chaos", body, adminAuth) }

	expect("no key", "auth:missing")
	expect("bad key", "auth:invalid", "X-API-Key: nope")
	expect("success", "auth:ok, chaos:off, ratelimit:ok, backend:ok", keyA)
	chaos(`{"slow_ms":20,"duration_sec":5}`)
	expect("delayed", "auth:ok, chaos:delayed, ratelimit:ok, backend:ok", keyA)
	expect("rate limited", "auth:ok, chaos:delayed, ratelimit:blocked", keyA)
	chaos(`{"drop_percent":100,"duration_sec":5}`)
	expect("dropped", "auth:ok, chaos:dropped", keyA)
	chaos(`{"fail_backend":true,"duration_sec":5}`)
	expect("failed", "auth:ok, chaos:failed", keyA)
	g.redis.Close()
	g.do("POST", "/admin/chaos/recover", "", adminAuth)
	expect("redis down", "auth:ok, chaos:off, ratelimit:unavailable", keyA)
}
