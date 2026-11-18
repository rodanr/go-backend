// Package health serves liveness and readiness probes.
//
// /livez answers "is the process running": it never touches dependencies, so a
// database outage cannot make an orchestrator kill healthy instances.
// /readyz answers "should this instance receive traffic": it runs the
// registered checks (database reachable, migrations current) and also turns
// unready as soon as shutdown begins, so a load balancer drains the instance
// before the listener closes.
package health

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// CheckFunc reports whether one dependency is usable.
type CheckFunc func(ctx context.Context) error

type check struct {
	name string
	fn   CheckFunc
}

// Handler serves the probes.
type Handler struct {
	log      *slog.Logger
	timeout  time.Duration
	checks   []check
	draining atomic.Bool
}

// New returns a Handler. Each check gets at most timeout to answer.
func New(log *slog.Logger, timeout time.Duration) *Handler {
	return &Handler{log: log, timeout: timeout}
}

// Add registers a readiness check. Call it before the server starts.
func (h *Handler) Add(name string, fn CheckFunc) { h.checks = append(h.checks, check{name, fn}) }

// SetDraining makes /readyz fail from now on. Call it when shutdown begins.
func (h *Handler) SetDraining() { h.draining.Store(true) }

// Register mounts the probes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /livez", h.livez)
	mux.HandleFunc("GET /readyz", h.readyz)
}

func (h *Handler) livez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type readiness struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	if h.draining.Load() {
		writeJSON(w, http.StatusServiceUnavailable, readiness{Status: "draining"})
		return
	}

	res := readiness{Status: "ok", Checks: make(map[string]string, len(h.checks))}
	status := http.StatusOK
	for _, c := range h.checks {
		ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
		err := c.fn(ctx)
		cancel()
		if err != nil {
			// The reason is logged, not returned: probe responses are public.
			h.log.WarnContext(r.Context(), "readiness check failed", "check", c.name, "error", err)
			res.Checks[c.name] = "failing"
			res.Status = "unavailable"
			status = http.StatusServiceUnavailable
			continue
		}
		res.Checks[c.name] = "ok"
	}
	writeJSON(w, status, res)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
