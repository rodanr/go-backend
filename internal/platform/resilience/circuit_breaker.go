// Package resilience provides pure standard-library resilience primitives for
// outbound calls: a CircuitBreaker, bounded exponential-backoff Retry with full
// jitter, and composable Policy execution.
//
// Do not stack Retry on top of a retrying background job worker (such as River)
// because that causes retry amplification; use CircuitBreaker alone inside
// workers, and Policy (Retry + CircuitBreaker) on synchronous external clients.
package resilience

import (
	"context"
	"errors"
	"sync"
	"time"

	"example.com/go-backend/internal/platform/clock"
)

// ErrCircuitOpen is returned immediately when a CircuitBreaker is open (or its
// half-open probe budget is already exhausted).
var ErrCircuitOpen = errors.New("resilience: circuit breaker is open")

// State is the current state of a CircuitBreaker.
type State string

// CircuitBreaker states.
const (
	StateClosed   State = "closed"
	StateOpen     State = "open"
	StateHalfOpen State = "half_open"
)

// CircuitBreakerConfig configures a CircuitBreaker.
type CircuitBreakerConfig struct {
	// FailureThreshold is consecutive failures before opening (default 5).
	FailureThreshold int
	// OpenWindow is how long the breaker stays open before probing (default 30s).
	OpenWindow time.Duration
	// HalfOpenMaxProbes is how many concurrent probes are allowed in half-open
	// state (default 1).
	HalfOpenMaxProbes int
	// CountError decides whether an error counts as a dependency failure.
	// Nil counts every non-nil error except context cancellation.
	CountError func(error) bool
}

// CircuitBreaker protects a downstream dependency by failing fast when it is
// unhealthy and probing cautiously before closing again.
type CircuitBreaker struct {
	cfg   CircuitBreakerConfig
	clock clock.Clock

	mu           sync.Mutex
	state        State
	failures     int
	openedAt     time.Time
	activeProbes int
}

// NewCircuitBreaker returns a CircuitBreaker in the closed state.
func NewCircuitBreaker(cfg CircuitBreakerConfig, clk clock.Clock) *CircuitBreaker {
	if cfg.FailureThreshold <= 0 {
		cfg.FailureThreshold = 5
	}
	if cfg.OpenWindow <= 0 {
		cfg.OpenWindow = 30 * time.Second
	}
	if cfg.HalfOpenMaxProbes <= 0 {
		cfg.HalfOpenMaxProbes = 1
	}
	if clk == nil {
		clk = clock.System{}
	}
	return &CircuitBreaker{cfg: cfg, clock: clk, state: StateClosed}
}

// State returns the current breaker state, accounting for an elapsed open window.
func (cb *CircuitBreaker) State() State {
	cb.mu.Lock()
	defer cb.mu.Unlock()
	if cb.state == StateOpen && !cb.clock.Now().Before(cb.openedAt.Add(cb.cfg.OpenWindow)) {
		return StateHalfOpen
	}
	return cb.state
}

var errPanicked = errors.New("resilience: protected call panicked")

// Execute runs fn if the circuit allows it, updating breaker state on return.
// A panic inside fn releases any half-open probe slot and re-opens the circuit
// before propagating the panic.
func (cb *CircuitBreaker) Execute(ctx context.Context, fn func(context.Context) error) error {
	probe, err := cb.beforeCall()
	if err != nil {
		return err
	}
	returned := false
	defer func() {
		if !returned {
			cb.afterCall(probe, errPanicked)
		}
	}()
	callErr := fn(ctx)
	returned = true
	cb.afterCall(probe, callErr)
	return callErr
}

func (cb *CircuitBreaker) beforeCall() (isProbe bool, err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	now := cb.clock.Now()
	switch cb.state {
	case StateClosed:
		return false, nil
	case StateOpen:
		if now.Before(cb.openedAt.Add(cb.cfg.OpenWindow)) {
			return false, ErrCircuitOpen
		}
		cb.state = StateHalfOpen
		cb.activeProbes = 1
		return true, nil
	case StateHalfOpen:
		if cb.activeProbes >= cb.cfg.HalfOpenMaxProbes {
			return false, ErrCircuitOpen
		}
		cb.activeProbes++
		return true, nil
	default:
		return false, nil
	}
}

func (cb *CircuitBreaker) afterCall(wasProbe bool, err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if wasProbe && cb.activeProbes > 0 {
		cb.activeProbes--
	}

	if err == nil {
		cb.failures = 0
		cb.state = StateClosed
		return
	}
	if !cb.countsAsFailure(err) {
		return
	}

	if cb.state == StateHalfOpen {
		cb.state = StateOpen
		cb.openedAt = cb.clock.Now()
		cb.failures = cb.cfg.FailureThreshold
		return
	}

	cb.failures++
	if cb.failures >= cb.cfg.FailureThreshold {
		cb.state = StateOpen
		cb.openedAt = cb.clock.Now()
	}
}

func (cb *CircuitBreaker) countsAsFailure(err error) bool {
	if cb.cfg.CountError != nil {
		return cb.cfg.CountError(err)
	}
	return !errors.Is(err, context.Canceled)
}
