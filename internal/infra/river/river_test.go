package river_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/platform/events"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/logging"
	"example.com/go-backend/internal/platform/metrics"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/testutil"
)

type blockArgs struct{}

func (blockArgs) Kind() string { return "test.block" }

type blockWorker struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
	result  chan string
}

func (w *blockWorker) Work(ctx context.Context, _ blockArgs) error {
	w.once.Do(func() { close(w.started) })
	select {
	case <-w.release:
		w.result <- "released"
		return nil
	case <-ctx.Done():
		w.result <- "cancelled"
		return ctx.Err()
	}
}

func TestRunningJobsFinishWhenStartContextIsCancelled(t *testing.T) {
	t.Parallel()

	pool := testutil.NewDB(t)
	w := &blockWorker{started: make(chan struct{}), release: make(chan struct{}), result: make(chan string, 4)}
	reg := jobs.NewRegistry()
	jobs.Register[blockArgs](reg, w)
	client := river.NewClient()
	runner, err := river.New(pool, client, reg, river.Config{
		Log: slog.New(slog.DiscardHandler), Workers: 1, PollInterval: 150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := runner.Service()

	startCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startDone := make(chan error, 1)
	go func() { startDone <- svc.Start(startCtx) }()

	if err := client.Enqueue(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.started:
	case <-time.After(10 * time.Second):
		t.Fatal("job did not start")
	}

	cancel()
	select {
	case got := <-w.result:
		t.Fatalf("running job ended as %q when start context was cancelled", got)
	case <-time.After(300 * time.Millisecond):
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	stopDone := make(chan error, 1)
	go func() { stopDone <- svc.Stop(stopCtx) }()
	close(w.release)

	if err := <-stopDone; err != nil {
		t.Fatalf("graceful stop: %v", err)
	}
	if got := <-w.result; got != "released" {
		t.Fatalf("job finished as %q, want released", got)
	}
	if err := <-startDone; err != nil {
		t.Fatalf("start returned %v", err)
	}
}

type traceArgs struct {
	Secret string `json:"secret"`
}

func (traceArgs) Kind() string { return "test.trace" }

type traceWorker struct {
	seen chan string
	fail bool
}

func (w *traceWorker) Work(ctx context.Context, _ traceArgs) error {
	id, _ := logging.Attr(ctx, "request_id")
	w.seen <- id
	if w.fail {
		return errors.New("downstream refused")
	}
	return nil
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func startTrace(t *testing.T, fail bool, logs *syncBuffer) (*river.Client, *traceWorker) {
	t.Helper()
	pool := testutil.NewDB(t)
	w := &traceWorker{seen: make(chan string, 4), fail: fail}
	reg := jobs.NewRegistry()
	jobs.Register[traceArgs](reg, w)
	client := river.NewClient()
	runner, err := river.New(pool, client, reg, river.Config{
		Log: logging.New(logs, logging.Options{Level: slog.LevelInfo, JSON: true}), Workers: 1, PollInterval: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := runner.Service()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		stop, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		_ = svc.Stop(stop)
		if err := <-done; err != nil {
			t.Errorf("runner exited with error: %v", err)
		}
	})
	return client, w
}

func TestTheRequestIDTravelsWithTheJob(t *testing.T) {
	t.Parallel()
	client, w := startTrace(t, false, &syncBuffer{})

	ctx := logging.With(context.Background(), slog.String("request_id", "req-123"))
	if err := client.Enqueue(ctx, traceArgs{Secret: "s"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-w.seen:
		if got != "req-123" {
			t.Fatalf("worker saw request id %q, want req-123", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("job did not run")
	}
}

func TestAFailingJobIsLoggedWithoutItsArguments(t *testing.T) {
	t.Parallel()
	logs := &syncBuffer{}
	client, w := startTrace(t, true, logs)

	if err := client.Enqueue(context.Background(), traceArgs{Secret: "token-do-not-log"}, &jobs.InsertOpts{MaxAttempts: 1}); err != nil {
		t.Fatal(err)
	}
	<-w.seen

	testutil.Eventually(t, "the failure record in the log", func() bool { return strings.Contains(logs.String(), "job failed") })
	out := logs.String()
	for _, want := range []string{`"kind":"test.trace"`, `"attempt":1`, `"will_retry":false`, "downstream refused"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "token-do-not-log") {
		t.Fatal("job arguments leaked into the log")
	}
}

type thingHappened struct {
	Name string `json:"name"`
}

const eventType = "test.thing_happened"

var at = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

type outboxHarness struct {
	pool   *pgxpool.Pool
	txMgr  *postgres.TxManager
	outbox *events.Outbox
	got    chan thingHappened
}

func startOutbox(t *testing.T, workers int, handler func(ctx context.Context, p thingHappened) error) *outboxHarness {
	t.Helper()
	pool := testutil.NewDB(t)
	h := &outboxHarness{pool: pool, txMgr: postgres.NewTxManager(pool), got: make(chan thingHappened, 16)}

	evReg := events.NewRegistry()
	events.Subscribe(evReg, "recorder", eventType, 1, func(ctx context.Context, _ events.Envelope, p thingHappened) error {
		if handler != nil {
			if err := handler(ctx, p); err != nil {
				return err
			}
		}
		h.got <- p
		return nil
	})

	jobReg := jobs.NewRegistry()
	events.RegisterWorker(jobReg, evReg)
	client := river.NewClient()
	h.outbox = events.NewOutbox(evReg, client)

	runner, err := river.New(pool, client, jobReg, river.Config{
		Log: slog.New(slog.DiscardHandler), Workers: workers, PollInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if workers > 0 {
		svc := runner.Service()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- svc.Start(ctx) }()
		t.Cleanup(func() {
			cancel()
			stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if err := svc.Stop(stopCtx); err != nil {
				t.Errorf("stop runner: %v", err)
			}
			if err := <-done; err != nil {
				t.Errorf("runner exited with error: %v", err)
			}
		})
	}
	return h
}

func (h *outboxHarness) publish(t *testing.T, name string, commit bool) events.Envelope {
	t.Helper()
	env, err := events.New(eventType, 1, ids.New(), at, thingHappened{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	errRollback := errors.New("rollback")
	err = h.txMgr.WithinTx(context.Background(), func(txCtx context.Context) error {
		if err := h.outbox.Publish(txCtx, env); err != nil {
			return err
		}
		if !commit {
			return errRollback
		}
		return nil
	})
	if commit && err != nil || !commit && !errors.Is(err, errRollback) {
		t.Fatalf("publish: %v", err)
	}
	return env
}

func (h *outboxHarness) waitFor(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-h.got:
		if got.Name != want {
			t.Fatalf("delivered %q, want %q", got.Name, want)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}

func (h *outboxHarness) jobCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE kind = 'event.deliver'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCommittedEventIsDeliveredToItsSubscriber(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 2, nil)
	h.publish(t, "first", true)
	h.waitFor(t, "first")
}

func TestRolledBackEventIsNeverDelivered(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 2, nil)
	h.publish(t, "rolled-back", false)
	h.publish(t, "committed", true)
	h.waitFor(t, "committed")
	if n := h.jobCount(t); n != 1 {
		t.Fatalf("%d delivery jobs exist, want 1", n)
	}
}

func TestPublishingTheSameEventTwiceDeliversOnce(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 0, nil)
	env := h.publish(t, "dup", true)
	if err := h.txMgr.WithinTx(context.Background(), func(txCtx context.Context) error {
		return h.outbox.Publish(txCtx, env)
	}); err != nil {
		t.Fatal(err)
	}
	if n := h.jobCount(t); n != 1 {
		t.Fatalf("%d jobs for one event and subscriber, want 1", n)
	}
}

func TestOutboxFailsClosedOutsideTransaction(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 0, nil)
	env, _ := events.New(eventType, 1, ids.New(), at, thingHappened{Name: "no-tx"})
	err := h.outbox.Publish(context.Background(), env)
	if !errors.Is(err, tx.ErrNoActiveTransaction) {
		t.Fatalf("err = %v, want tx.ErrNoActiveTransaction", err)
	}
}

func TestFailedHandlerIsRetried(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	h := startOutbox(t, 2, func(context.Context, thingHappened) error {
		if attempts.Add(1) == 1 {
			return errors.New("transient failure")
		}
		return nil
	})
	h.publish(t, "flaky", true)
	h.waitFor(t, "flaky")
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d, want retry", attempts.Load())
	}
}

func TestInsertOnlyRunnerCanPublishButDoesNotWork(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 0, nil)
	h.publish(t, "queued", true)
	select {
	case p := <-h.got:
		t.Fatalf("insert-only runner must not execute jobs: %+v", p)
	case <-time.After(400 * time.Millisecond):
	}
	if n := h.jobCount(t); n != 1 {
		t.Fatalf("jobs = %d, want 1", n)
	}
}

func TestEventsWithoutSubscribersCostNothing(t *testing.T) {
	t.Parallel()
	h := startOutbox(t, 0, nil)
	env, _ := events.New("test.nobody_listens", 1, ids.New(), at, thingHappened{})
	if err := h.txMgr.WithinTx(context.Background(), func(txCtx context.Context) error {
		return h.outbox.Publish(txCtx, env)
	}); err != nil {
		t.Fatal(err)
	}
	if n := h.jobCount(t); n != 0 {
		t.Fatalf("jobs = %d, want none", n)
	}
}

func TestUnboundClientFailsLoudly(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	outbox := events.NewOutbox(func() *events.Registry {
		r := events.NewRegistry()
		events.Subscribe(r, "s", eventType, 1, func(context.Context, events.Envelope, thingHappened) error { return nil })
		return r
	}(), river.NewClient())
	env, _ := events.New(eventType, 1, ids.New(), at, thingHappened{})
	err := postgres.NewTxManager(pool).WithinTx(context.Background(), func(txCtx context.Context) error {
		return outbox.Publish(txCtx, env)
	})
	if !errors.Is(err, jobs.ErrNotBound) {
		t.Fatalf("err = %v, want ErrNotBound", err)
	}
}

type noopArgs struct{}

func (noopArgs) Kind() string { return "test.noop" }

func TestJobQueueGauges(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	client := river.NewClient()
	if _, err := river.New(pool, client, jobs.NewRegistry(), river.Config{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for range 3 {
		if err := client.Enqueue(ctx, noopArgs{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE river_job SET scheduled_at = now() - interval '10 minutes' WHERE id = (SELECT min(id) FROM river_job)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO river_job (state, max_attempts, kind, args, finalized_at) VALUES ('discarded', 1, 'test.noop', '{}', now())`); err != nil {
		t.Fatal(err)
	}
	r := metrics.NewRegistry()
	r.Register(river.NewJobsMetrics(pool, nil))

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/metrics", nil))
	out := rec.Body.String()

	for _, want := range []string{
		"jobs_collector_up 1",
		`jobs{state="available"} 3`,
		`jobs{state="running"} 0`,
		"jobs_discarded_last_hour 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestAnUnreadableQueueIsReportedNotHidden(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	testutil.OwnerExec(t, pool, `ALTER TABLE river_job RENAME TO river_job_gone`)
	r := metrics.NewRegistry()
	r.Register(river.NewJobsMetrics(pool, nil))

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if out := rec.Body.String(); !strings.Contains(out, "jobs_collector_up 0") {
		t.Fatalf("a scrape that could not read the queue must say so:\n%s", out)
	}
}
