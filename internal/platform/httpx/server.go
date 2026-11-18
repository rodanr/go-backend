package httpx

import (
	"log/slog"
	"net/http"
	"time"
)

// NewServer returns an http.Server with the timeouts a public API needs.
// ReadHeaderTimeout defends against slowloris; the others bound how long a
// single connection may hold resources. Handlers that stream or run long can
// extend their own deadline with http.NewResponseController.
func NewServer(addr string, handler http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
}
