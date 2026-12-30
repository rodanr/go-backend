package tx_test

import (
	"context"
	"errors"
	"testing"

	"example.com/go-backend/internal/platform/tx"
)

func TestNoopManagerRunsClosure(t *testing.T) {
	t.Parallel()

	var called bool
	if err := (tx.Noop{}).WithinTx(context.Background(), func(context.Context) error {
		called = true
		return nil
	}); err != nil {
		t.Fatalf("WithinTx() = %v, want nil", err)
	}
	if !called {
		t.Fatal("closure was not executed")
	}

	want := errors.New("boom")
	if err := (tx.Noop{}).WithinTx(context.Background(), func(context.Context) error {
		return want
	}); !errors.Is(err, want) {
		t.Fatalf("WithinTx() = %v, want %v", err, want)
	}
}
