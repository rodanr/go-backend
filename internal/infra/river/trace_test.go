package river

import (
	"context"
	"log/slog"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"example.com/go-backend/internal/platform/logging"
)

func TestJobMetadataPropagatesRequestIDAndW3CTraceContext(t *testing.T) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)
	ctx = logging.With(ctx, slog.String("request_id", "req-123"))

	ro := toRiverOpts(ctx, nil)
	if len(ro.Metadata) == 0 {
		t.Fatal("expected metadata with request_id and traceparent")
	}

	var gotReqID string
	var gotTraceID string
	w := &dynamicWorker{
		work: func(workCtx context.Context, _ []byte) error {
			gotReqID, _ = logging.Attr(workCtx, "request_id")
			gotTraceID = trace.SpanContextFromContext(workCtx).TraceID().String()
			return nil
		},
	}
	err := w.Work(context.Background(), &river.Job[dynamicArgs]{
		JobRow: &rivertype.JobRow{Metadata: ro.Metadata},
	})
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	if gotReqID != "req-123" {
		t.Fatalf("request_id = %q, want req-123", gotReqID)
	}
	if gotTraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("trace_id = %q, want 4bf92f3577b34da6a3ce929d0e0e4736", gotTraceID)
	}
}
