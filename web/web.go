// Package web holds the static pages served by the gateway.
package web

import (
	_ "embed"
	"net/http"
)

//go:embed home.html
var homeHTML []byte

//go:embed demo.html
var demoHTML []byte

//go:embed about.html
var aboutHTML []byte

// Home serves the page that introduces the project.
func Home(w http.ResponseWriter, _ *http.Request) { servePage(w, homeHTML) }

// Demo serves the interactive demo page.
func Demo(w http.ResponseWriter, _ *http.Request) { servePage(w, demoHTML) }

// About serves the architecture page.
func About(w http.ResponseWriter, _ *http.Request) { servePage(w, aboutHTML) }

func servePage(w http.ResponseWriter, page []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(page)
}
