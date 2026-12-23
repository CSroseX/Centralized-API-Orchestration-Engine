// Package proxy forwards requests to backend services.
package proxy

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/CSroseX/Centralized-API-Orchestration-Engine/internal/httpx"
)

// statusClientClosedRequest is nginx's code for "the client left first". The
// client never sees it, but it keeps these out of the error metrics.
const statusClientClosedRequest = 499

// New returns a handler that forwards requests to target. The backend must
// start answering within timeout; after that a response may stream freely.
func New(target *url.URL, timeout time.Duration) http.Handler {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: min(timeout, 3*time.Second)}).DialContext
	transport.ResponseHeaderTimeout = timeout
	transport.MaxIdleConnsPerHost = 100 // the default of 2 reconnects constantly under load

	p := httputil.NewSingleHostReverseProxy(target)
	p.Transport = transport
	p.ErrorHandler = handleError
	return p
}

func handleError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	var netErr net.Error
	switch {
	case errors.As(err, &tooLarge):
		httpx.Error(w, http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large.")
	case errors.Is(err, context.Canceled):
		w.WriteHeader(statusClientClosedRequest)
	case errors.As(err, &netErr) && netErr.Timeout():
		log.Printf("backend timeout: %v", err)
		httpx.Error(w, http.StatusGatewayTimeout, "backend_timeout", "The backend took too long to answer.")
	default:
		log.Printf("backend error: %v", err)
		httpx.Error(w, http.StatusBadGateway, "backend_unavailable", "The backend is not reachable.")
	}
}
