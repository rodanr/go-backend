// Package otel adapts OpenTelemetry tracing to the template's pure
// platform/telemetry port, HTTP middleware (otelhttp), and slog trace
// correlation. When no TracerProvider is configured it is a zero-overhead no-op.
package otel

import (
	"context"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/telemetry"
)

// Setup installs the global W3C TraceContext propagator and, when provider is
// non-nil, sets it as the global TracerProvider.
func Setup(provider trace.TracerProvider) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	if provider != nil {
		otel.SetTracerProvider(provider)
	}
}

// Tracer adapts an OpenTelemetry trace.Tracer to platform/telemetry.Tracer.
type Tracer struct {
	tr trace.Tracer
}

var _ telemetry.Tracer = (*Tracer)(nil)

// NewTracer returns a platform/telemetry.Tracer backed by provider (or the
// global OpenTelemetry provider when provider is nil).
func NewTracer(provider trace.TracerProvider, scope string) *Tracer {
	if provider == nil {
		provider = otel.GetTracerProvider()
	}
	return &Tracer{tr: provider.Tracer(scope)}
}

// Start implements telemetry.Tracer.
func (t *Tracer) Start(ctx context.Context, name string, attrs ...telemetry.Attr) (context.Context, telemetry.Span) {
	kvs := make([]attribute.KeyValue, len(attrs))
	for i, a := range attrs {
		kvs[i] = attribute.String(a.Key, a.Value)
	}
	ctx, sp := t.tr.Start(ctx, name, trace.WithAttributes(kvs...))
	return ctx, otelSpan{sp: sp}
}

type otelSpan struct{ sp trace.Span }

func (s otelSpan) SetAttributes(attrs ...telemetry.Attr) {
	kvs := make([]attribute.KeyValue, len(attrs))
	for i, a := range attrs {
		kvs[i] = attribute.String(a.Key, a.Value)
	}
	s.sp.SetAttributes(kvs...)
}

func (s otelSpan) RecordError(err error) {
	if err == nil {
		return
	}
	s.sp.RecordError(err)
	s.sp.SetStatus(codes.Error, err.Error())
}

func (s otelSpan) End() { s.sp.End() }

// HTTPMiddleware wraps requests in an OpenTelemetry HTTP span, skipping
// liveness and readiness health probes.
func HTTPMiddleware(operation string) httpx.Middleware {
	mw := otelhttp.NewMiddleware(operation,
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/livez" && r.URL.Path != "/readyz"
		}),
	)
	return func(next http.Handler) http.Handler { return mw(next) }
}

// LogHandler wraps an slog.Handler to enrich every log record with trace_id and
// span_id when ctx carries a valid OpenTelemetry SpanContext.
func LogHandler(next slog.Handler) slog.Handler { return traceLogHandler{next: next} }

type traceLogHandler struct{ next slog.Handler }

func (h traceLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h traceLogHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r = r.Clone()
		r.AddAttrs(
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	}
	return h.next.Handle(ctx, r)
}

func (h traceLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return traceLogHandler{next: h.next.WithAttrs(attrs)}
}

func (h traceLogHandler) WithGroup(name string) slog.Handler {
	return traceLogHandler{next: h.next.WithGroup(name)}
}
