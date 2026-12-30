package metrics

import (
	"context"
	"sort"
	"sync"
	"time"
)

// CQRS records execution counts and latencies of decorated commands and queries.
type CQRS struct {
	mu      sync.Mutex
	counts  map[cqrsKey]uint64
	latency map[cqrsOp]*histogram
}

type cqrsKey struct {
	kind, name, outcome string
}

type cqrsOp struct {
	kind, name string
}

// NewCQRS returns an empty CQRS collector.
func NewCQRS() *CQRS {
	return &CQRS{
		counts:  map[cqrsKey]uint64{},
		latency: map[cqrsOp]*histogram{},
	}
}

// ObserveCQRS records one command or query execution.
func (c *CQRS) ObserveCQRS(kind, name, outcome string, d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[cqrsKey{kind, name, outcome}]++
	op := cqrsOp{kind, name}
	hist := c.latency[op]
	if hist == nil {
		hist = &histogram{counts: make([]uint64, len(latencyBounds()))}
		c.latency[op] = hist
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
func (c *CQRS) Collect(_ context.Context, w *Writer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys := make([]cqrsKey, 0, len(c.counts))
	for k := range c.counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		return a.kind+a.name+a.outcome < b.kind+b.name+b.outcome
	})
	for _, k := range keys {
		w.Counter("cqrs_executions_total", "Command and query executions, by kind, name and outcome.",
			float64(c.counts[k]), "kind", k.kind, "name", k.name, "outcome", k.outcome)
	}
	ops := make([]cqrsOp, 0, len(c.latency))
	for op := range c.latency {
		ops = append(ops, op)
	}
	sort.Slice(ops, func(i, j int) bool {
		return ops[i].kind+ops[i].name < ops[j].kind+ops[j].name
	})
	for _, op := range ops {
		hist := c.latency[op]
		w.Histogram("cqrs_duration_seconds", "Time to execute a command or query, by kind and name.",
			latencyBounds(), hist.counts, hist.sum, hist.count, "kind", op.kind, "name", op.name)
	}
}
