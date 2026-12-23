// Package proxy forwards requests to backend services.
package proxy

import (
	"net/http"
	"net/http/httputil"
	"net/url"
)

// New returns a handler that forwards requests to target.
func New(target *url.URL) http.Handler {
	return httputil.NewSingleHostReverseProxy(target)
}
