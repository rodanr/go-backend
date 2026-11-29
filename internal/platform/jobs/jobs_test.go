package jobs_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/logging"
	"example.com/go-backend/internal/testutil"
)

type blockArgs struct{}

func (blockArgs) Kind() string { return "test.block" }

// blockWorker runs until released and records whether it finished or was
// cancelled, which is what a deploy (SIGTERM) must not do to a running job.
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

// TestRunningJobsFinishWhenStartContextIsCancelled: shutdown cancels the context
// passed to Start (the signal context). River treats that as an abrupt stop and
// cancels running jobs, so the graceful Stop never gets a chance to wait for them.
func TestRunningJobsFinishWhenStartContextIsCancelled(t *testing.T) {
	t.Parallel()

	pool := testutil.NewDB(t)
	w := &blockWorker{started: make(chan struct{}), release: make(chan struct{}), result: make(chan string, 4)}
	reg := jobs.NewRegistry()
	jobs.Register[blockArgs](reg, w)
	client := jobs.NewClient()
	runner, err := jobs.New(pool, client, reg, jobs.Config{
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

	if err := client.Insert(context.Background(), blockArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.started:
	case <-time.After(10 * time.Second):
		t.Fatal("job did not start")
	}

	cancel() // what SIGTERM does
	select {
	case got := <-w.result:
		t.Fatalf("running job ended as %q when the start context was cancelled; it must keep running until Stop", got)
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

// syncBuffer is a log sink safe for the runner's goroutines.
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

func startTrace(t *testing.T, fail bool, logs *syncBuffer) (*jobs.Client, *traceWorker) {
	t.Helper()
	pool := testutil.NewDB(t)
	w := &traceWorker{seen: make(chan string, 4), fail: fail}
	reg := jobs.NewRegistry()
	jobs.Register[traceArgs](reg, w)
	client := jobs.NewClient()
	runner, err := jobs.New(pool, client, reg, jobs.Config{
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

// A failed email can only be traced to the request that caused it if the id
// travels with the job.
func TestTheRequestIDTravelsWithTheJob(t *testing.T) {
	t.Parallel()
	client, w := startTrace(t, false, &syncBuffer{})

	ctx := logging.With(context.Background(), slog.String("request_id", "req-123"))
	if err := client.Insert(ctx, traceArgs{Secret: "s"}, nil); err != nil {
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

// Failures must be visible as structured log lines (kind, attempt, will_retry)
// that an alert can match, and must not copy the job's arguments into the log.
func TestAFailingJobIsLoggedWithoutItsArguments(t *testing.T) {
	t.Parallel()
	logs := &syncBuffer{}
	client, w := startTrace(t, true, logs)

	if err := client.Insert(context.Background(), traceArgs{Secret: "token-do-not-log"}, &jobs.InsertOpts{MaxAttempts: 1}); err != nil {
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
