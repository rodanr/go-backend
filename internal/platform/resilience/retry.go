package resilience

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// RetryConfig configures bounded exponential backoff with full jitter.
type RetryConfig struct {
	// MaxAttempts is the total number of attempts including the first (default 3).
	MaxAttempts int
	// BaseDelay is the initial backoff ceiling before jitter (default 50ms).
	BaseDelay time.Duration
	// MaxDelay caps the backoff ceiling (default 2s).
	MaxDelay time.Duration
	// IsRetryable reports whether err should be retried. Nil retries any error
	// except context cancellation, deadline exceeded, and ErrCircuitOpen.
	IsRetryable func(error) bool
}

// Retry executes fn up to MaxAttempts times with full-jitter exponential backoff.
func Retry(ctx context.Context, cfg RetryConfig, fn func(context.Context) error) error {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.BaseDelay <= 0 {
		cfg.BaseDelay = 50 * time.Millisecond
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = 2 * time.Second
	}

	var err error
	for attempt := 1; attempt <= cfg.MaxAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if err != nil {
				return errors.Join(err, ctxErr)
			}
			return ctxErr
		}
		err = fn(ctx)
		if err == nil || attempt == cfg.MaxAttempts || !shouldRetry(cfg, err) {
			return err
		}
		delay := fullJitterDelay(attempt, cfg.BaseDelay, cfg.MaxDelay)
		if waitErr := wait(ctx, delay); waitErr != nil {
			return errors.Join(err, waitErr)
		}
	}
	return err
}

func shouldRetry(cfg RetryConfig, err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrCircuitOpen) {
		return false
	}
	if cfg.IsRetryable != nil {
		return cfg.IsRetryable(err)
	}
	return true
}

func fullJitterDelay(attempt int, base, capDelay time.Duration) time.Duration {
	shift := min(attempt-1, 20)
	ceiling := base << shift
	if ceiling <= 0 || ceiling > capDelay {
		ceiling = capDelay
	}
	if ceiling <= 1 {
		return ceiling
	}
	return rand.N(ceiling) //nolint:gosec // backoff jitter does not need cryptographic randomness
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Policy composes optional Retry around an optional CircuitBreaker.
type Policy struct {
	Retry   *RetryConfig
	Breaker *CircuitBreaker
}

// Execute runs fn through the configured resilience layers.
func (p Policy) Execute(ctx context.Context, fn func(context.Context) error) error {
	call := fn
	if p.Breaker != nil {
		orig := call
		call = func(c context.Context) error {
			return p.Breaker.Execute(c, orig)
		}
	}
	if p.Retry != nil {
		return Retry(ctx, *p.Retry, call)
	}
	return call(ctx)
}
