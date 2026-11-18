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

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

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
