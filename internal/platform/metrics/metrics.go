// Package metrics exposes what an operator needs to see in the Prometheus text
// format, with the standard library only: request rate, errors and latency per
// route, the database pool, and the job queue (how much is waiting, how old the
// oldest job is, how many were discarded). It is served on a listener of its own
// (METRICS_ADDR), never on the public mux.
//
// Metrics are deliberately few and low-cardinality: labels are route patterns,
// methods and status codes, never ids, paths or users.
package metrics

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/pg"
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

// latencyBounds returns the request duration buckets, in seconds.
func latencyBounds() []float64 {
	return []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}
}

// HTTP counts requests and times them per route. It implements the observer that
// httpx.AccessLog calls once per request.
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

// Observe records one finished request.
func (h *HTTP) Observe(route, method string, status int, d time.Duration) {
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

// Collect implements Collector.
func (r *Runtime) Collect(_ context.Context, w *Writer) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	w.Gauge("process_uptime_seconds", "Seconds since the process started.", time.Since(r.started).Seconds())
	w.Gauge("go_goroutines", "Number of goroutines.", float64(runtime.NumGoroutine()))
	w.Gauge("go_memstats_alloc_bytes", "Bytes of allocated heap objects.", float64(m.Alloc))
}

// Pool reports the database connection pool.
type Pool struct{ pool *pgxpool.Pool }

// NewPool returns a collector for pool.
func NewPool(pool *pgxpool.Pool) *Pool { return &Pool{pool: pool} }

// Collect implements Collector.
func (p *Pool) Collect(_ context.Context, w *Writer) {
	s := p.pool.Stat()
	w.Gauge("db_pool_connections", "Connections in the pool, by state.", float64(s.AcquiredConns()), "state", "acquired")
	w.Gauge("db_pool_connections", "Connections in the pool, by state.", float64(s.IdleConns()), "state", "idle")
	w.Gauge("db_pool_max_connections", "Configured pool size.", float64(s.MaxConns()))
	w.Counter("db_pool_acquires_total", "Connection acquisitions.", float64(s.AcquireCount()))
	w.Counter("db_pool_empty_acquires_total", "Acquisitions that had to wait because every connection was busy.", float64(s.EmptyAcquireCount()))
	w.Counter("db_pool_acquire_wait_seconds_total", "Total time spent waiting to acquire a connection.", s.AcquireDuration().Seconds())
}

// Jobs reports the job queue from the river_job table: how much work is waiting
// in each state, how old the oldest waiting job is, and how many were discarded
// (failed for good) in the last hour. Results are cached for a few seconds so
// scraping cannot become load.
type Jobs struct {
	db  pg.Querier
	ttl time.Duration

	mu      sync.Mutex
	fetched time.Time
	states  []jobState
	dropped int64
	err     error
}

type jobState struct {
	state string
	count int64
	age   float64
}

// NewJobs returns a collector reading the queue through db.
func NewJobs(db pg.Querier) *Jobs { return &Jobs{db: db, ttl: 5 * time.Second} }

func (j *Jobs) refresh(ctx context.Context) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.fetched.IsZero() && time.Since(j.fetched) < j.ttl {
		return
	}
	j.fetched = time.Now()
	j.states, j.dropped, j.err = nil, 0, nil
	rows, err := j.db.Query(ctx, `
		SELECT state::text, count(*), coalesce(extract(epoch FROM now() - min(scheduled_at)), 0)::float8
		FROM river_job WHERE state IN ('available', 'running', 'retryable', 'scheduled') GROUP BY state`)
	if err != nil {
		j.err = err
		return
	}
	defer rows.Close()
	for rows.Next() {
		var s jobState
		if err := rows.Scan(&s.state, &s.count, &s.age); err != nil {
			j.err = err
			return
		}
		j.states = append(j.states, s)
	}
	if j.err = rows.Err(); j.err != nil {
		return
	}
	j.err = j.db.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'discarded' AND finalized_at > now() - interval '1 hour'`).Scan(&j.dropped)
}

// Collect implements Collector.
func (j *Jobs) Collect(ctx context.Context, w *Writer) {
	j.refresh(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.err != nil {
		w.Gauge("jobs_collector_up", "1 when the job queue could be read for this scrape.", 0)
		return
	}
	w.Gauge("jobs_collector_up", "1 when the job queue could be read for this scrape.", 1)
	seen := map[string]bool{}
	for _, s := range j.states {
		seen[s.state] = true
		w.Gauge("jobs", "Jobs waiting or running, by state.", float64(s.count), "state", s.state)
		w.Gauge("jobs_oldest_age_seconds", "Age of the oldest job in the state, counted from when it was due.", s.age, "state", s.state)
	}
	for _, state := range []string{"available", "running", "retryable", "scheduled"} {
		if !seen[state] {
			w.Gauge("jobs", "Jobs waiting or running, by state.", 0, "state", state)
			w.Gauge("jobs_oldest_age_seconds", "Age of the oldest job in the state, counted from when it was due.", 0, "state", state)
		}
	}
	w.Gauge("jobs_discarded_last_hour", "Jobs that failed for good (no retries left) in the last hour: an email or event that will not be delivered.", float64(j.dropped))
}
