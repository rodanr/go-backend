package jobs_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/jobs"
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
