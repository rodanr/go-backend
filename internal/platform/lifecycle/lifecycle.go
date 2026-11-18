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

// Run starts every service and blocks until ctx is cancelled or one service
// fails. It then drains, waits DrainDelay, and stops services in reverse start
// order within the grace period. It returns the joined startup and shutdown
// errors.
func Run(ctx context.Context, opts Options, services ...Service) error {
	failed := make(chan error, len(services))
	done := make(chan struct{}, len(services))

	for _, s := range services {
		go func() {
			defer func() { done <- struct{}{} }()
			if err := s.Start(ctx); err != nil {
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

	// Shutdown must complete even though ctx is already cancelled.
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opts.Grace)
	defer cancel()

	if opts.Drain != nil {
		opts.Drain()
	}
	if opts.DrainDelay > 0 {
		select {
		case <-time.After(opts.DrainDelay):
		case <-shutCtx.Done():
		}
	}

	var stopErrs []error
	for _, s := range slices.Backward(services) {
		if err := s.Stop(shutCtx); err != nil {
			stopErrs = append(stopErrs, fmt.Errorf("stop %s: %w", s.Name, err))
		}
	}
	for range services {
		select {
		case <-done:
		case <-shutCtx.Done():
			stopErrs = append(stopErrs, errors.New("services did not stop within the grace period"))
			return errors.Join(append([]error{runErr}, stopErrs...)...)
		}
	}
	return errors.Join(append([]error{runErr}, stopErrs...)...)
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
		Stop: srv.Shutdown,
	}
}
