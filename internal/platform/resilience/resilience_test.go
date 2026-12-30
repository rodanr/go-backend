package resilience_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/resilience"
)

func TestCircuitBreakerOpensProbesAndCloses(t *testing.T) {
	t.Parallel()

	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	cb := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{
		FailureThreshold:  2,
		OpenWindow:        10 * time.Second,
		HalfOpenMaxProbes: 1,
	}, clk)

	depErr := errors.New("upstream 503")
	if err := cb.Execute(context.Background(), func(context.Context) error { return depErr }); !errors.Is(err, depErr) {
		t.Fatalf("first call = %v, want %v", err, depErr)
	}
	if cb.State() != resilience.StateClosed {
		t.Fatalf("state after 1 failure = %s, want closed", cb.State())
	}

	if err := cb.Execute(context.Background(), func(context.Context) error { return depErr }); !errors.Is(err, depErr) {
		t.Fatalf("second call = %v, want %v", err, depErr)
	}
	if cb.State() != resilience.StateOpen {
		t.Fatalf("state after 2 failures = %s, want open", cb.State())
	}

	// Open breaker fails fast without invoking fn.
	called := false
	err := cb.Execute(context.Background(), func(context.Context) error {
		called = true
		return nil
	})
	if !errors.Is(err, resilience.ErrCircuitOpen) || called {
		t.Fatalf("open breaker err=%v called=%v, want ErrCircuitOpen without calling fn", err, called)
	}

	// Advance past open window -> half-open probe fails -> re-opens.
	clk.Advance(10 * time.Second)
	if cb.State() != resilience.StateHalfOpen {
		t.Fatalf("state after window = %s, want half_open", cb.State())
	}
	if err := cb.Execute(context.Background(), func(context.Context) error { return depErr }); !errors.Is(err, depErr) {
		t.Fatalf("probe failure = %v, want %v", err, depErr)
	}
	if cb.State() != resilience.StateOpen {
		t.Fatalf("state after failed probe = %s, want open", cb.State())
	}

	// Advance again -> half-open probe succeeds -> closes.
	clk.Advance(10 * time.Second)
	if err := cb.Execute(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("successful probe = %v, want nil", err)
	}
	if cb.State() != resilience.StateClosed {
		t.Fatalf("state after successful probe = %s, want closed", cb.State())
	}
}

func TestRetrySucceedsAfterTransientFailures(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	err := resilience.Retry(context.Background(), resilience.RetryConfig{
		MaxAttempts: 3,
		BaseDelay:   time.Millisecond,
		MaxDelay:    5 * time.Millisecond,
	}, func(context.Context) error {
		if attempts.Add(1) < 3 {
			return errors.New("temporary")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Retry() = %v, want nil", err)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestRetryStopsImmediatelyOnNonRetryableOrOpenCircuit(t *testing.T) {
	t.Parallel()

	permanent := errors.New("400 bad request")
	var attempts atomic.Int32
	err := resilience.Retry(context.Background(), resilience.RetryConfig{
		MaxAttempts: 5,
		BaseDelay:   time.Millisecond,
		IsRetryable: func(e error) bool { return !errors.Is(e, permanent) },
	}, func(context.Context) error {
		attempts.Add(1)
		return permanent
	})
	if !errors.Is(err, permanent) || attempts.Load() != 1 {
		t.Fatalf("err=%v attempts=%d, want permanent after 1 attempt", err, attempts.Load())
	}

	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	cb := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{FailureThreshold: 1, OpenWindow: time.Minute}, clk)
	p := resilience.Policy{
		Retry:   &resilience.RetryConfig{MaxAttempts: 5, BaseDelay: time.Millisecond},
		Breaker: cb,
	}
	attempts.Store(0)
	err = p.Execute(context.Background(), func(context.Context) error {
		attempts.Add(1)
		return errors.New("down")
	})
	// Attempt 1 fails and opens the circuit; attempt 2 hits ErrCircuitOpen and stops retrying.
	if !errors.Is(err, resilience.ErrCircuitOpen) || attempts.Load() != 1 {
		t.Fatalf("err=%v attempts=%d, want ErrCircuitOpen after 1 real call", err, attempts.Load())
	}
}

func TestCircuitBreakerPanicInHalfOpenDoesNotWedge(t *testing.T) {
	t.Parallel()

	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	cb := resilience.NewCircuitBreaker(resilience.CircuitBreakerConfig{
		FailureThreshold:  1,
		OpenWindow:        10 * time.Second,
		HalfOpenMaxProbes: 1,
	}, clk)

	_ = cb.Execute(context.Background(), func(context.Context) error { return errors.New("down") })
	clk.Advance(10 * time.Second)

	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = cb.Execute(context.Background(), func(context.Context) error { panic("boom") })
	}()
	if !panicked {
		t.Fatal("expected panic to propagate")
	}
	if cb.State() != resilience.StateOpen {
		t.Fatalf("state after half-open panic = %s, want open", cb.State())
	}

	// After the next open window, a healthy probe must be allowed and close the breaker.
	clk.Advance(10 * time.Second)
	if err := cb.Execute(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("probe after panic window = %v, want nil (breaker must not wedge)", err)
	}
	if cb.State() != resilience.StateClosed {
		t.Fatalf("state after recovery = %s, want closed", cb.State())
	}
}
