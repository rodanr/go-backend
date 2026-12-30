// Package lifecycle starts long-running components together and stops them in
// a safe order.
//
// Business code never starts goroutines; anything long-running (the HTTP
// server, the job runner) is a Service here, so startup failures, shutdown
// order and the grace period are handled in exactly one place.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"
)

// Service is one long-running component.
type Service struct {
	Name string
	// Start blocks until the service stops or fails. It must return nil on a
	// clean stop.
	Start func(ctx context.Context) error
	// Stop asks the service to finish within ctx's deadline.
	Stop func(ctx context.Context) error
	// StopBudget optionally caps how much of the remaining shutdown grace this
	// service may consume (for example, REQUEST_TIMEOUT for HTTP or 2s for
	// metrics). Zero means an equal share of what remains after reserving
	// explicit budgets for services stopped later.
	StopBudget time.Duration
}

// Options tune Run.
type Options struct {
	Log *slog.Logger
	// Grace is the total time allowed for shutdown after the first signal.
	Grace time.Duration
	// Drain runs first when shutdown begins (mark the instance unready).
	Drain func()
	// DrainDelay is how long to keep serving after Drain, so load balancers
	// notice the instance is unready before its listener closes.
	DrainDelay time.Duration
}

// ErrNotStopped is reported when a service has not returned from Start by the
// end of the grace period.
var ErrNotStopped = errors.New("services did not stop within the grace period")

// Run starts every service and blocks until ctx is cancelled or one service
// fails. It then drains, waits DrainDelay (not after a failure: nothing is
// healthy to keep serving), and stops services in reverse start order, each
// with its own slice of the grace period, so one that ignores its deadline
// cannot leave the ones after it no time. It returns the joined startup and
// shutdown errors.
//
// The context passed to Start is cancelled as soon as shutdown begins, so a
// service that merely waits for it (the job runner) returns promptly. A service
// must keep serving until its Stop is called.
func Run(ctx context.Context, opts Options, services ...Service) error {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	failed := make(chan error, len(services))
	done := make(chan struct{}, len(services))

	for _, s := range services {
		go func() {
			defer func() { done <- struct{}{} }()
			if err := s.Start(runCtx); err != nil {
				failed <- fmt.Errorf("%s: %w", s.Name, err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
		opts.Log.InfoContext(ctx, "shutdown requested")
	case runErr = <-failed:
		opts.Log.ErrorContext(ctx, "service failed, shutting down", "error", runErr)
	}
	cancelRun()

	// Shutdown must complete even though ctx is already cancelled.
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opts.Grace)
	defer cancel()

	if opts.Drain != nil {
		opts.Drain()
	}
	if opts.DrainDelay > 0 && runErr == nil {
		t := time.NewTimer(opts.DrainDelay)
		select {
		case <-t.C:
		case <-shutCtx.Done():
			t.Stop()
		}
	}

	var stopErrs []error
	for i, s := range slices.Backward(services) {
		remaining := max(time.Until(deadlineOf(shutCtx)), 0)
		var budget time.Duration
		if s.StopBudget > 0 {
			budget = min(s.StopBudget, remaining)
		} else {
			var reserved time.Duration
			unbudgeted := 1
			for j := range i {
				if services[j].StopBudget > 0 {
					reserved += services[j].StopBudget
				} else {
					unbudgeted++
				}
			}
			budget = max(remaining-reserved, 0) / time.Duration(unbudgeted)
		}
		stopCtx, cancelStop := context.WithTimeout(shutCtx, budget)
		if err := s.Stop(stopCtx); err != nil {
			stopErrs = append(stopErrs, fmt.Errorf("stop %s: %w", s.Name, err))
		}
		cancelStop()
	}
	for range services {
		select {
		case <-done:
		case <-shutCtx.Done():
			stopErrs = append(stopErrs, ErrNotStopped)
			return errors.Join(append([]error{runErr}, stopErrs...)...)
		}
	}
	return errors.Join(append([]error{runErr}, stopErrs...)...)
}

// deadlineOf returns ctx's deadline (Run always sets one).
func deadlineOf(ctx context.Context) time.Time {
	d, _ := ctx.Deadline()
	return d
}

// HTTPServer adapts an *http.Server to a Service.
func HTTPServer(name string, srv *http.Server) Service {
	return Service{
		Name: name,
		Start: func(context.Context) error {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		},
		Stop: func(ctx context.Context) error {
			if err := srv.Shutdown(ctx); err != nil {
				_ = srv.Close() // drop connections that outlived the deadline
				return err
			}
			return nil
		},
	}
}
