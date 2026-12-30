package telemetry_test

import (
	"context"
	"errors"
	"testing"

	"example.com/go-backend/internal/platform/telemetry"
)

func TestNoopTracer(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	nextCtx, span := (telemetry.NoopTracer{}).Start(ctx, "op", telemetry.String("kind", "command"))
	if nextCtx != ctx {
		t.Fatal("NoopTracer must return the original context")
	}
	span.SetAttributes(telemetry.String("outcome", "ok"))
	span.RecordError(errors.New("ignored"))
	span.End()
}
