package gateway

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/config"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/middleware"
	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/reqinfo"
)

func TestBackendFailures(t *testing.T) {
	g := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/slow" {
			<-r.Context().Done()
			return
		}
		io.Copy(io.Discard, r.Body)
	}, func(c *config.Config) {
		c.UpstreamTimeout = 200 * time.Millisecond
		c.MaxBodyBytes = 100
		c.OrderServiceURL, _ = url.Parse("http://127.0.0.1:1") // nothing listens here
	})
	res, body := g.get("/users/slow", keyA)
	wantStatus(t, res, body, 504)
	res, body = g.get("/orders", keyA)
	wantStatus(t, res, body, 502)
	res, body = g.do("POST", "/users", strings.Repeat("x", 101), keyA)
	wantStatus(t, res, body, 413)
	res, body = g.do("POST", "/users", strings.Repeat("x", 100), keyA)
	wantStatus(t, res, body, 200)
}

func TestServerHasTimeouts(t *testing.T) {
	s := newServer(nil)
	if s.ReadHeaderTimeout == 0 || s.ReadTimeout == 0 || s.WriteTimeout == 0 || s.IdleTimeout == 0 {
		t.Errorf("missing timeout: %+v", s)
	}
}

func TestSlowHeadersAreCutOff(t *testing.T) {
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ReadHeaderTimeout = 100 * time.Millisecond
	server.Start()
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: x\r\n") // never finished
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(conn); err != nil {
		t.Errorf("connection still open: %v", err)
	}
}

// Read and write timeouts must not end a stream that keeps sending.
func TestStreamsOutliveTimeouts(t *testing.T) {
	const timeout = 200 * time.Millisecond
	handler := middleware.Observe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < 8; i++ {
			select {
			case <-r.Context().Done():
				t.Error("request cancelled while streaming")
				return
			case <-time.After(timeout / 2):
			}
			io.WriteString(w, "x")
			http.NewResponseController(w).Flush()
		}
	}), timeout, func(*reqinfo.Info, int, time.Duration) {})
	server := httptest.NewUnstartedServer(handler)
	server.Config.ReadTimeout = timeout
	server.Config.WriteTimeout = timeout
	server.Start()
	defer server.Close()
	for method, send := range map[string]io.Reader{"GET": nil, "POST": strings.NewReader("body")} {
		req, _ := http.NewRequest(method, server.URL, send)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		if string(body) != "xxxxxxxx" || err != nil {
			t.Errorf("%s: got %q, %v", method, body, err)
		}
	}
}

func TestShutdownFinishesActiveRequests(t *testing.T) {
	started := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		io.WriteString(w, "finished")
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, listener, handler) }()
	body := make(chan string, 1)
	go func() {
		res, err := http.Get("http://" + listener.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		b, _ := io.ReadAll(res.Body)
		body <- string(b)
	}()
	<-started
	stop()
	if got := <-body; got != "finished" {
		t.Errorf("active request got %q", got)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve: %v", err)
	}
}
