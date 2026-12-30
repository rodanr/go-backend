// Package telemetry defines the technology-agnostic tracing port used by
// application decorators and platform middleware. Concrete SDK wiring (such as
// OpenTelemetry) lives in internal/infra/otel; when unconfigured, NoopTracer
// adds zero overhead.
package telemetry

import "context"

// Span represents one timed operation in a distributed trace.
type Span interface {
	// SetAttributes attaches low-cardinality key-value pairs (never secrets or PII).
	SetAttributes(attrs ...Attr)
	// RecordError marks the span as failed with a safe error code or message.
	RecordError(err error)
	// End finishes the span.
	End()
}

// Attr is a key-value span attribute.
type Attr struct {
	Key   string
	Value string
}

// String constructs a string attribute.
func String(key, value string) Attr { return Attr{Key: key, Value: value} }

// Tracer starts spans attached to context.Context.
type Tracer interface {
	Start(ctx context.Context, name string, attrs ...Attr) (context.Context, Span)
}

// NoopTracer returns a no-op Span without allocating.
type NoopTracer struct{}

// Start implements Tracer.
func (NoopTracer) Start(ctx context.Context, _ string, _ ...Attr) (context.Context, Span) {
	return ctx, noopSpan{}
}

type noopSpan struct{}

func (noopSpan) SetAttributes(...Attr) {}
func (noopSpan) RecordError(error)     {}
func (noopSpan) End()                  {}
