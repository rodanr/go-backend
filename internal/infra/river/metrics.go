package river

import (
	"context"
	"sync"
	"time"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/metrics"
)

// JobsMetrics reports River queue depth, age and discarded counts as Prometheus metrics.
type JobsMetrics struct {
	db    postgres.Querier
	clock clock.Clock
	ttl   time.Duration

	mu      sync.Mutex
	fetched time.Time
	states  []jobState
	queues  []queueState
	dropped int64
	err     error
}

var _ metrics.Collector = (*JobsMetrics)(nil)

type jobState struct {
	state string
	count int64
	age   float64
}

type queueState struct {
	queue string
	state string
	count int64
}

// NewJobsMetrics returns a collector reading river_job through db.
func NewJobsMetrics(db postgres.Querier, clk clock.Clock) *JobsMetrics {
	if clk == nil {
		clk = clock.System{}
	}
	return &JobsMetrics{db: db, clock: clk, ttl: 5 * time.Second}
}

func (j *JobsMetrics) refresh(ctx context.Context) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.clock.Now()
	if !j.fetched.IsZero() && now.Sub(j.fetched) < j.ttl {
		return
	}
	j.fetched = now
	j.states, j.queues, j.dropped, j.err = nil, nil, 0, nil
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
	qRows, err := j.db.Query(ctx, `
		SELECT queue, state::text, count(*)
		FROM river_job WHERE state IN ('available', 'running', 'retryable', 'scheduled') GROUP BY queue, state ORDER BY queue, state`)
	if err != nil {
		j.err = err
		return
	}
	defer qRows.Close()
	for qRows.Next() {
		var q queueState
		if err := qRows.Scan(&q.queue, &q.state, &q.count); err != nil {
			j.err = err
			return
		}
		j.queues = append(j.queues, q)
	}
	if j.err = qRows.Err(); j.err != nil {
		return
	}
	j.err = j.db.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'discarded' AND finalized_at > now() - interval '1 hour'`).Scan(&j.dropped)
}

// Collect implements metrics.Collector.
func (j *JobsMetrics) Collect(ctx context.Context, w *metrics.Writer) {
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
	for _, q := range j.queues {
		w.Gauge("jobs_queue", "Jobs waiting or running, by queue and state.", float64(q.count), "queue", q.queue, "state", q.state)
	}
	w.Gauge("jobs_discarded_last_hour", "Jobs that failed for good (no retries left) in the last hour: an email or event that will not be delivered.", float64(j.dropped))
}
