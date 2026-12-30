// Package cqrs defines lightweight, statically typed Command and Query handler
// interfaces and composable decorators for logging, metrics, and tracing.
//
// There is no reflection-based command bus: handlers remain plain typed Go
// interfaces with full compile-time safety and direct code navigation.
package cqrs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/telemetry"
)

// CommandHandler executes a write command that returns only an error.
type CommandHandler[C any] interface {
	Handle(ctx context.Context, cmd C) error
}

// CommandResultHandler executes a write command that returns a result DTO.
type CommandResultHandler[C, R any] interface {
	Handle(ctx context.Context, cmd C) (R, error)
}

// QueryHandler executes a read-only query and returns a read DTO.
type QueryHandler[Q, R any] interface {
	Handle(ctx context.Context, q Q) (R, error)
}

// CommandFunc adapts a plain function to CommandHandler.
type CommandFunc[C any] func(ctx context.Context, cmd C) error

// Handle implements CommandHandler.
func (f CommandFunc[C]) Handle(ctx context.Context, cmd C) error { return f(ctx, cmd) }

// CommandResultFunc adapts a plain function to CommandResultHandler.
type CommandResultFunc[C, R any] func(ctx context.Context, cmd C) (R, error)

// Handle implements CommandResultHandler.
func (f CommandResultFunc[C, R]) Handle(ctx context.Context, cmd C) (R, error) { return f(ctx, cmd) }

// QueryFunc adapts a plain function to QueryHandler.
type QueryFunc[Q, R any] func(ctx context.Context, q Q) (R, error)

// Handle implements QueryHandler.
func (f QueryFunc[Q, R]) Handle(ctx context.Context, q Q) (R, error) { return f(ctx, q) }

// Metrics records command and query execution counts and durations.
type Metrics interface {
	ObserveCQRS(kind, name, outcome string, d time.Duration)
}

// Decorators bundles cross-cutting dependencies shared by all decorated handlers.
type Decorators struct {
	Log     *slog.Logger
	Metrics Metrics
	Tracer  telemetry.Tracer
	Clock   clock.Clock
}

func (d Decorators) defaults() Decorators {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Tracer == nil {
		d.Tracer = telemetry.NoopTracer{}
	}
	if d.Clock == nil {
		d.Clock = clock.System{}
	}
	return d
}

// DecorateCommand wraps h with tracing, metrics and secret-safe structured logging.
// It never logs command payloads or fields.
func DecorateCommand[C any](name string, h CommandHandler[C], d Decorators) CommandHandler[C] {
	d = d.defaults()
	return CommandFunc[C](func(ctx context.Context, cmd C) error {
		return run(ctx, "command", name, d, func(c context.Context) error {
			return h.Handle(c, cmd)
		})
	})
}

// DecorateCommandResult wraps h with tracing, metrics and secret-safe structured logging.
// It never logs command payloads or fields.
func DecorateCommandResult[C, R any](name string, h CommandResultHandler[C, R], d Decorators) CommandResultHandler[C, R] {
	d = d.defaults()
	return CommandResultFunc[C, R](func(ctx context.Context, cmd C) (R, error) {
		var res R
		err := run(ctx, "command", name, d, func(c context.Context) error {
			var innerErr error
			res, innerErr = h.Handle(c, cmd)
			return innerErr
		})
		return res, err
	})
}

// DecorateQuery wraps h with tracing, metrics and secret-safe structured logging.
// It never logs query payloads or fields.
func DecorateQuery[Q, R any](name string, h QueryHandler[Q, R], d Decorators) QueryHandler[Q, R] {
	d = d.defaults()
	return QueryFunc[Q, R](func(ctx context.Context, q Q) (R, error) {
		var res R
		err := run(ctx, "query", name, d, func(c context.Context) error {
			var innerErr error
			res, innerErr = h.Handle(c, q)
			return innerErr
		})
		return res, err
	})
}

func run(ctx context.Context, kind, name string, d Decorators, fn func(context.Context) error) error {
	ctx, span := d.Tracer.Start(ctx, kind+"."+name,
		telemetry.String("cqrs.kind", kind),
		telemetry.String("cqrs.name", name),
	)
	defer span.End()

	start := d.Clock.Now()
	err := fn(ctx)
	dur := d.Clock.Now().Sub(start)

	outcome := "ok"
	code := ""
	domainErr := false
	if err != nil {
		outcome = "error"
		if appErr, ok := errors.AsType[*errs.Error](err); ok {
			code = appErr.Code
			span.SetAttributes(telemetry.String("error.code", code))
			if appErr.Kind != errs.KindInternal && appErr.Kind != errs.KindUnavailable && appErr.Kind != errs.KindTimeout {
				domainErr = true
			} else {
				span.RecordError(err)
			}
		} else {
			span.RecordError(err)
		}
	}
	span.SetAttributes(telemetry.String("cqrs.outcome", outcome))

	if d.Metrics != nil {
		d.Metrics.ObserveCQRS(kind, name, outcome, dur)
	}

	if err != nil {
		if domainErr {
			d.Log.DebugContext(ctx, "cqrs handled with domain error",
				"kind", kind, "name", name, "outcome", outcome, "error_code", code, "duration_ms", dur.Milliseconds())
		} else {
			d.Log.ErrorContext(ctx, "cqrs failed",
				"kind", kind, "name", name, "outcome", outcome, "error_code", code, "duration_ms", dur.Milliseconds(), "error", err)
		}
	} else {
		d.Log.DebugContext(ctx, "cqrs handled",
			"kind", kind, "name", name, "outcome", outcome, "duration_ms", dur.Milliseconds())
	}
	return err
}
