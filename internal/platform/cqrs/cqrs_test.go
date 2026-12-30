package cqrs_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/logging"
)

type spyMetrics struct {
	kind, name, outcome string
	calls               int
}

func (s *spyMetrics) ObserveCQRS(kind, name, outcome string, _ time.Duration) {
	s.kind, s.name, s.outcome = kind, name, outcome
	s.calls++
}

func TestDecoratorsNeverLogCommandPayloads(t *testing.T) {
	t.Parallel()

	type secretCmd struct {
		Email    string
		Password string
	}

	var buf bytes.Buffer
	log := logging.New(&buf, logging.Options{Level: slog.LevelDebug, JSON: true})
	m := &spyMetrics{}
	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))

	h := cqrs.DecorateCommand("identity.login", cqrs.CommandFunc[secretCmd](func(context.Context, secretCmd) error {
		return errs.Invalid("invalid_credentials", "bad")
	}), cqrs.Decorators{Log: log, Metrics: m, Clock: clk})

	err := h.Handle(context.Background(), secretCmd{Email: "alice@example.com", Password: "super-secret-password"})
	if err == nil {
		t.Fatal("expected error")
	}
	if m.calls != 1 || m.kind != "command" || m.name != "identity.login" || m.outcome != "error" {
		t.Fatalf("unexpected metrics: %+v", m)
	}
	logged := buf.String()
	if strings.Contains(logged, "super-secret-password") || strings.Contains(logged, "alice@example.com") {
		t.Fatalf("command payload leaked into logs:\n%s", logged)
	}
	if !strings.Contains(logged, `"error_code":"invalid_credentials"`) {
		t.Fatalf("expected error_code in logs:\n%s", logged)
	}
}

func TestDecorateQueryAndCommandResult(t *testing.T) {
	t.Parallel()

	m := &spyMetrics{}
	q := cqrs.DecorateQuery("notes.get", cqrs.QueryFunc[string, int](func(_ context.Context, s string) (int, error) {
		return len(s), nil
	}), cqrs.Decorators{Metrics: m})

	got, err := q.Handle(context.Background(), "hello")
	if err != nil || got != 5 || m.kind != "query" || m.outcome != "ok" {
		t.Fatalf("query got=(%d, %v) metrics=%+v", got, err, m)
	}

	boom := errors.New("db down")
	c := cqrs.DecorateCommandResult("notes.create", cqrs.CommandResultFunc[string, string](func(context.Context, string) (string, error) {
		return "", boom
	}), cqrs.Decorators{Metrics: m})
	if _, err := c.Handle(context.Background(), "x"); !errors.Is(err, boom) || m.outcome != "error" {
		t.Fatalf("command result err=%v metrics=%+v", err, m)
	}
}
