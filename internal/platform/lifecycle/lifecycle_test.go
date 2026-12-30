package lifecycle_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/lifecycle"
)

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

// recorder is a Service whose Start blocks until Stop is called.
type recorder struct {
	name    string
	events  *[]string
	mu      *sync.Mutex
	release chan struct{}
	stopErr error
}

func newRecorder(name string, events *[]string, mu *sync.Mutex) *recorder {
	return &recorder{name: name, events: events, mu: mu, release: make(chan struct{})}
}

func (r *recorder) log(s string) {
	r.mu.Lock()
	*r.events = append(*r.events, s)
	r.mu.Unlock()
}

func (r *recorder) service() lifecycle.Service {
	return lifecycle.Service{
		Name: r.name,
		Start: func(context.Context) error {
			<-r.release
			return nil
		},
		Stop: func(context.Context) error {
			r.log("stop " + r.name)
			close(r.release)
			return r.stopErr
		},
	}
}

func TestRunStopsInReverseOrderAfterDrain(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var events []string
	a, b := newRecorder("api", &events, &mu), newRecorder("jobs", &events, &mu)

	// Shutdown requested from the start: Run must still start, drain and stop
	// everything in order, whatever the scheduling.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := lifecycle.Run(ctx, lifecycle.Options{
		Log:   quiet(),
		Grace: time.Second,
		Drain: func() { mu.Lock(); events = append(events, "drain"); mu.Unlock() },
	}, a.service(), b.service())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	got := ""
	for _, e := range events {
		got += e + ","
	}
	if got != "drain,stop jobs,stop api," {
		t.Fatalf("order = %s, want drain then reverse start order", got)
	}
}

func TestRunShutsDownWhenAServiceFails(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var events []string
	healthy := newRecorder("api", &events, &mu)
	boom := errors.New("listen: address in use")
	failing := lifecycle.Service{
		Name:  "broken",
		Start: func(context.Context) error { return boom },
		Stop:  func(context.Context) error { return nil },
	}

	err := lifecycle.Run(context.Background(), lifecycle.Options{Log: quiet(), Grace: time.Second}, healthy.service(), failing)

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the startup failure", err)
	}
	if len(events) != 1 || events[0] != "stop api" {
		t.Fatalf("healthy service must be stopped too: %v", events)
	}
}

func TestRunReportsStopErrors(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var events []string
	svc := newRecorder("api", &events, &mu)
	svc.stopErr = errors.New("context deadline exceeded")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := lifecycle.Run(ctx, lifecycle.Options{Log: quiet(), Grace: time.Second}, svc.service())

	if err == nil {
		t.Fatal("stop errors must be returned")
	}
}

// ctxService is a Service whose Start only returns when its context is cancelled
// (like jobs.Runner.Service), and whose Stop does nothing.
func ctxService(name string) lifecycle.Service {
	return lifecycle.Service{
		Name:  name,
		Start: func(ctx context.Context) error { <-ctx.Done(); return nil },
		Stop:  func(context.Context) error { return nil },
	}
}

// A failed service must not leave the others blocked until the grace period
// ends: Run cancels the context it started them with.
func TestFailureDoesNotWaitForTheGracePeriodOrTheDrainDelay(t *testing.T) {
	t.Parallel()

	boom := errors.New("listen: address in use")
	failing := lifecycle.Service{
		Name:  "http",
		Start: func(context.Context) error { return boom },
		Stop:  func(context.Context) error { return nil },
	}

	began := time.Now()
	err := lifecycle.Run(context.Background(), lifecycle.Options{
		Log: quiet(), Grace: 5 * time.Second, DrainDelay: 3 * time.Second,
	}, ctxService("jobs"), failing)

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the startup failure", err)
	}
	if err != nil && errors.Is(err, lifecycle.ErrNotStopped) {
		t.Fatalf("a clean stop was reported as stuck: %v", err)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("shutdown took %v after a startup failure; it must not wait for the grace period or the drain delay", took)
	}
}

// One service that ignores its stop deadline must not use up the budget of the
// services stopped after it.
func TestEachServiceGetsItsOwnSliceOfTheGracePeriod(t *testing.T) {
	t.Parallel()

	stuck := lifecycle.Service{
		Name:  "stuck",
		Start: func(ctx context.Context) error { <-ctx.Done(); return nil },
		Stop:  func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
	}
	var laterBudget time.Duration
	later := lifecycle.Service{
		Name:  "later",
		Start: func(ctx context.Context) error { <-ctx.Done(); return nil },
		Stop: func(ctx context.Context) error {
			d, ok := ctx.Deadline()
			if !ok || ctx.Err() != nil {
				return errors.New("later service started with no usable stop deadline")
			}
			laterBudget = time.Until(d)
			return nil
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Stop order is reverse start order: stuck stops first.
	err := lifecycle.Run(ctx, lifecycle.Options{Log: quiet(), Grace: 600 * time.Millisecond}, later, stuck)
	if err == nil {
		t.Fatal("the stuck service must be reported")
	}
	if laterBudget < 150*time.Millisecond {
		t.Fatalf("the service stopped after a stuck one had only %v left", laterBudget)
	}
}

func TestStopBudgetGivesHTTPFullRequestTimeoutWhilePreservingWorkerAndMetricsHeadroom(t *testing.T) {
	t.Parallel()

	var httpBudget, jobsBudget, metricsBudget time.Duration
	capture := func(name string, budget time.Duration, dst *time.Duration) lifecycle.Service {
		return lifecycle.Service{
			Name:       name,
			StopBudget: budget,
			Start:      func(ctx context.Context) error { <-ctx.Done(); return nil },
			Stop: func(ctx context.Context) error {
				d, ok := ctx.Deadline()
				if !ok {
					return errors.New("missing stop deadline")
				}
				*dst = time.Until(d)
				return nil
			},
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Total grace 1s: metrics reserves 100ms, http gets 600ms, jobs gets the remainder.
	err := lifecycle.Run(ctx, lifecycle.Options{Log: quiet(), Grace: time.Second},
		capture("metrics", 100*time.Millisecond, &metricsBudget),
		capture("jobs", 0, &jobsBudget),
		capture("http", 600*time.Millisecond, &httpBudget),
	)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if httpBudget < 500*time.Millisecond {
		t.Fatalf("http got %v, want ~600ms (its explicit StopBudget, not 1/3 of grace)", httpBudget)
	}
	if jobsBudget < 750*time.Millisecond {
		t.Fatalf("jobs got %v, want ~900ms (remaining grace minus metrics reserve)", jobsBudget)
	}
	if metricsBudget < 50*time.Millisecond || metricsBudget > 150*time.Millisecond {
		t.Fatalf("metrics got %v, want ~100ms", metricsBudget)
	}
}
