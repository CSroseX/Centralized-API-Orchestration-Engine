// Package web holds the static pages served by the gateway.
package web

import (
	_ "embed"
	"net/http"
)

//go:embed demo.html
var demoHTML []byte

//go:embed about.html
var aboutHTML []byte

// Demo serves the interactive demo page.
func Demo(w http.ResponseWriter, r *http.Request) { servePage(w, r, demoHTML) }

// About serves the architecture page.
func About(w http.ResponseWriter, r *http.Request) { servePage(w, r, aboutHTML) }

func servePage(w http.ResponseWriter, r *http.Request, page []byte) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(page)
}
