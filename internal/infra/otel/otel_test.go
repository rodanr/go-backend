package otel_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	infraotel "example.com/go-backend/internal/infra/otel"
	"example.com/go-backend/internal/platform/telemetry"
)

func TestLogHandlerInjectsTraceAndSpanIDsWhenPresent(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	h := infraotel.LogHandler(slog.NewJSONHandler(&buf, nil))
	log := slog.New(h)

	tid, _ := trace.TraceIDFromHex("0102030405060708090a0b0c0d0e0f10")
	sid, _ := trace.SpanIDFromHex("0102030405060708")
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	log.InfoContext(ctx, "hello")
	out := buf.String()
	if !strings.Contains(out, `"trace_id":"0102030405060708090a0b0c0d0e0f10"`) ||
		!strings.Contains(out, `"span_id":"0102030405060708"`) {
		t.Fatalf("missing trace correlation in log:\n%s", out)
	}
}

func TestTracerAndHTTPMiddlewareWorkWithNoopProvider(t *testing.T) {
	t.Parallel()

	infraotel.Setup(nil)
	tr := infraotel.NewTracer(noop.NewTracerProvider(), "test")
	ctx, sp := tr.Start(context.Background(), "command.notes.create", telemetry.String("cqrs.kind", "command"))
	sp.SetAttributes(telemetry.String("cqrs.outcome", "ok"))
	sp.RecordError(errors.New("err"))
	sp.End()

	mw := infraotel.HTTPMiddleware("http")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, p := range []string{"/livez", "/v1/notes"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", p, rec.Code)
		}
	}
}

func TestHTTPMiddlewareExtractsW3CTraceparentIntoLogs(t *testing.T) {
	infraotel.Setup(nil)

	var buf bytes.Buffer
	log := slog.New(infraotel.LogHandler(slog.NewJSONHandler(&buf, nil)))

	mw := infraotel.HTTPMiddleware("http")
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.InfoContext(r.Context(), "inside handler")
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/notes", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if out := buf.String(); !strings.Contains(out, `"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("expected trace_id extracted from traceparent in logs:\n%s", out)
	}
}
