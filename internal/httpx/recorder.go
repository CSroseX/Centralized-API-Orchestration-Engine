package httpx

import (
	"bufio"
	"net"
	"net/http"
)

// Recorder remembers the status of a response. Unwrap and Hijack keep
// flushing (streaming) and connection upgrades working through it.
type Recorder struct {
	http.ResponseWriter
	status int
}

// NewRecorder wraps w.
func NewRecorder(w http.ResponseWriter) *Recorder { return &Recorder{ResponseWriter: w} }

// Status returns the status sent so far, or 0 if nothing was sent.
func (rec *Recorder) Status() int { return rec.status }

func (rec *Recorder) WriteHeader(status int) {
	// 1xx responses are followed by a final one.
	if rec.status == 0 && status >= 200 {
		rec.status = status
	}
	rec.ResponseWriter.WriteHeader(status)
}

func (rec *Recorder) Write(b []byte) (int, error) {
	if rec.status == 0 {
		rec.WriteHeader(http.StatusOK)
	}
	return rec.ResponseWriter.Write(b)
}

// Unwrap is used by http.ResponseController to find optional features.
func (rec *Recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// Hijack hands over the connection, for example for a WebSocket.
func (rec *Recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(rec.ResponseWriter).Hijack()
	if err == nil && rec.status == 0 {
		rec.status = http.StatusSwitchingProtocols
	}
	return conn, rw, err
}
