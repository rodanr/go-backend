// Package metrics exposes Prometheus text-format metrics using only the
// standard library: HTTP request rates/latencies, CQRS command/query metrics,
// and Go runtime stats. Infrastructure-specific collectors (such as database
// pool or job queue metrics) implement Collector in internal/infra/.
package metrics

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"runtime"
	rtmetrics "runtime/metrics"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Collector writes metric families for one scrape.
type Collector interface {
	Collect(ctx context.Context, w *Writer)
}

// Registry is the set of collectors served at /metrics.
type Registry struct {
	mu         sync.Mutex
	collectors []Collector
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry { return &Registry{} }

// Register adds a collector. Call it before the server starts.
func (r *Registry) Register(c Collector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.collectors = append(r.collectors, c)
}

// Handler serves the Prometheus text format on any path it is mounted at.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		collectors := slices.Clone(r.collectors)
		r.mu.Unlock()

		ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
		defer cancel()
		out := &Writer{seen: map[string]bool{}}
		for _, c := range collectors {
			c.Collect(ctx, out)
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(out.b.String()))
	})
}

// Writer builds one scrape's output. Families are announced once (HELP and TYPE).
type Writer struct {
	b    strings.Builder
	seen map[string]bool
}

func (w *Writer) family(name, help, typ string) {
	if w.seen[name] {
		return
	}
	w.seen[name] = true
	fmt.Fprintf(&w.b, "# HELP %s %s\n# TYPE %s %s\n", name, escapeHelp(help), name, typ)
}

// Gauge writes one gauge sample; labels are alternating names and values.
func (w *Writer) Gauge(name, help string, v float64, labels ...string) {
	w.family(name, help, "gauge")
	w.sample(name, labels, v)
}

// Counter writes one counter sample.
func (w *Writer) Counter(name, help string, v float64, labels ...string) {
	w.family(name, help, "counter")
	w.sample(name, labels, v)
}

// Histogram writes one labelled histogram: counts[i] is the number of
// observations at most bounds[i] (not cumulative), and count includes the rest.
func (w *Writer) Histogram(name, help string, bounds []float64, counts []uint64, sum float64, count uint64, labels ...string) {
	w.family(name, help, "histogram")
	var cumulative uint64
	for i, bound := range bounds {
		cumulative += counts[i]
		w.sample(name+"_bucket", append(slices.Clone(labels), "le", formatFloat(bound)), float64(cumulative))
	}
	w.sample(name+"_bucket", append(slices.Clone(labels), "le", "+Inf"), float64(count))
	w.sample(name+"_sum", labels, sum)
	w.sample(name+"_count", labels, float64(count))
}

func (w *Writer) sample(name string, labels []string, v float64) {
	w.b.WriteString(name)
	if len(labels) > 0 {
		w.b.WriteByte('{')
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				w.b.WriteByte(',')
			}
			fmt.Fprintf(&w.b, `%s="%s"`, labels[i], escapeLabel(labels[i+1]))
		}
		w.b.WriteByte('}')
	}
	w.b.WriteByte(' ')
	w.b.WriteString(formatFloat(v))
	w.b.WriteByte('\n')
}

func formatFloat(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func escapeHelp(s string) string { return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s) }

func latencyBounds() []float64 {
	return []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
}

// HTTP counts requests and times them per route.
type HTTP struct {
	mu       sync.Mutex
	requests map[requestKey]uint64
	latency  map[string]*histogram
}

type requestKey struct {
	route, method string
	status        int
}

type histogram struct {
	counts []uint64
	sum    float64
	count  uint64
}

// NewHTTP returns an empty HTTP collector.
func NewHTTP() *HTTP {
	return &HTTP{requests: map[requestKey]uint64{}, latency: map[string]*histogram{}}
}

// Observe records one finished request. Non-standard HTTP methods are collapsed
// to "OTHER" so arbitrary attacker-controlled verbs cannot cause unbounded
// metric cardinality.
func (h *HTTP) Observe(route, method string, status int, d time.Duration) {
	method = normalizeMethod(method)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests[requestKey{route, method, status}]++
	hist := h.latency[route]
	if hist == nil {
		hist = &histogram{counts: make([]uint64, len(latencyBounds()))}
		h.latency[route] = hist
	}
	seconds := d.Seconds()
	hist.sum += seconds
	hist.count++
	bounds := latencyBounds()
	if i := sort.SearchFloat64s(bounds, seconds); i < len(bounds) {
		hist.counts[i]++
	}
}

// Collect implements Collector.
func (h *HTTP) Collect(_ context.Context, w *Writer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	keys := make([]requestKey, 0, len(h.requests))
	for k := range h.requests {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		return a.route+a.method+strconv.Itoa(a.status) < b.route+b.method+strconv.Itoa(b.status)
	})
	for _, k := range keys {
		w.Counter("http_requests_total", "Requests served, by route pattern, method and status.",
			float64(h.requests[k]), "route", k.route, "method", k.method, "status", strconv.Itoa(k.status))
	}
	routes := make([]string, 0, len(h.latency))
	for r := range h.latency {
		routes = append(routes, r)
	}
	sort.Strings(routes)
	for _, r := range routes {
		hist := h.latency[r]
		w.Histogram("http_request_duration_seconds", "Time to serve a request, by route pattern.",
			latencyBounds(), hist.counts, hist.sum, hist.count, "route", r)
	}
}

// Runtime reports the Go runtime and process uptime.
type Runtime struct{ started time.Time }

// NewRuntime returns a Runtime collector whose uptime starts at started.
func NewRuntime(started time.Time) *Runtime { return &Runtime{started: started} }

// Collect implements Collector without triggering a stop-the-world ReadMemStats pause.
func (r *Runtime) Collect(_ context.Context, w *Writer) {
	samples := []rtmetrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	rtmetrics.Read(samples)
	var allocBytes float64
	if samples[0].Value.Kind() == rtmetrics.KindUint64 {
		allocBytes = float64(samples[0].Value.Uint64())
	}
	w.Gauge("process_uptime_seconds", "Seconds since the process started.", time.Since(r.started).Seconds())
	w.Gauge("go_goroutines", "Number of goroutines.", float64(runtime.NumGoroutine()))
	w.Gauge("go_memstats_alloc_bytes", "Bytes of allocated heap objects.", allocBytes)
}

func normalizeMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	default:
		return "OTHER"
	}
}
