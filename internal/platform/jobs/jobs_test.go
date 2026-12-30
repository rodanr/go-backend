package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/jobs"
)

type sampleArgs struct {
	ID string `json:"id"`
}

func (sampleArgs) Kind() string { return "sample.work" }

type sampleWorker struct{ got string }

func (w *sampleWorker) Work(_ context.Context, a sampleArgs) error {
	w.got = a.ID
	return nil
}

func TestRegistryDispatchesTypedWorkerAndPeriodic(t *testing.T) {
	t.Parallel()

	reg := jobs.NewRegistry()
	w := &sampleWorker{}
	jobs.Register[sampleArgs](reg, w)
	jobs.RegisterPeriodic(reg, time.Hour, func() sampleArgs { return sampleArgs{ID: "p1"} })

	workers := reg.Workers()
	if len(workers) != 1 || workers[0].Kind != "sample.work" {
		t.Fatalf("unexpected workers: %+v", workers)
	}
	if err := workers[0].WorkJSON(context.Background(), []byte(`{"id":"abc"}`)); err != nil {
		t.Fatalf("WorkJSON: %v", err)
	}
	if w.got != "abc" {
		t.Fatalf("got = %q, want abc", w.got)
	}
	if err := workers[0].WorkJSON(context.Background(), []byte(`{bad json`)); !jobs.IsCancelled(err) {
		t.Fatalf("invalid json must return cancelled error, got %v", err)
	}
	if len(reg.Periodic()) != 1 {
		t.Fatalf("periodic count = %d, want 1", len(reg.Periodic()))
	}
}

func TestCancelWrapsError(t *testing.T) {
	t.Parallel()

	base := errors.New("bad input")
	if jobs.IsCancelled(base) {
		t.Fatal("plain error must not be cancelled")
	}
	c := jobs.Cancel(base)
	if !jobs.IsCancelled(c) || !errors.Is(c, base) {
		t.Fatalf("Cancel(%v) = %v", base, c)
	}
}
