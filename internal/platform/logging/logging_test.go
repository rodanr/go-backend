package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"example.com/go-backend/internal/platform/logging"
)

func TestContextAttributesAreLogged(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelInfo, JSON: true})

	ctx := logging.With(context.Background(), slog.String("request_id", "req-1"))
	ctx = logging.With(ctx, slog.String("operation", "CreateNote"))
	log.InfoContext(ctx, "handled", "status", 201)

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("log line is not JSON: %v: %s", err, buf.String())
	}
	if rec["request_id"] != "req-1" || rec["operation"] != "CreateNote" || rec["status"] != float64(201) {
		t.Fatalf("missing attributes: %v", rec)
	}
}

func TestWithDoesNotLeakIntoParentContext(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelInfo, JSON: true})

	parent := context.Background()
	_ = logging.With(parent, slog.String("request_id", "child-only"))
	log.InfoContext(parent, "plain")

	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	if _, found := rec["request_id"]; found {
		t.Fatal("attributes leaked into the parent context")
	}
}

func TestLevelFiltering(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelWarn})
	log.InfoContext(context.Background(), "dropped")
	if buf.Len() != 0 {
		t.Fatalf("info should be filtered at warn level: %s", buf.String())
	}
}
