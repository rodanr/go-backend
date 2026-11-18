package errs_test

import (
	"errors"
	"fmt"
	"testing"

	"example.com/go-backend/internal/platform/errs"
)

func TestKindOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want errs.Kind
	}{
		{"nil-like plain error is internal", errors.New("boom"), errs.KindInternal},
		{"sentinel", errs.ErrNotFound, errs.KindNotFound},
		{"wrapped by fmt", fmt.Errorf("load note: %w", errs.ErrForbidden), errs.KindForbidden},
		{"wrapped with cause", errs.Wrap(errs.ErrConflict, errors.New("db")), errs.KindConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := errs.KindOf(tt.err); got != tt.want {
				t.Fatalf("KindOf() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWrapDoesNotMutateSentinel(t *testing.T) {
	t.Parallel()

	cause := errors.New("connection reset")
	wrapped := errs.Wrap(errs.ErrUnavailable, cause)

	if errs.ErrUnavailable.Err != nil {
		t.Fatal("Wrap mutated the shared sentinel")
	}
	if !errors.Is(wrapped, cause) {
		t.Fatal("wrapped error must expose its cause to errors.Is")
	}
}

func TestIsByCode(t *testing.T) {
	t.Parallel()

	err := fmt.Errorf("outer: %w", errs.ErrVersionMismatch)
	if !errs.Is(err, errs.CodeVersionMismatch) {
		t.Fatal("expected code match through wrapping")
	}
	if errs.Is(err, errs.CodeNotFound) {
		t.Fatal("unexpected code match")
	}
}

func TestWithFieldsCopies(t *testing.T) {
	t.Parallel()

	base := errs.Invalid(errs.CodeInvalidRequest, "bad input")
	got := errs.WithFields(base, errs.FieldError{Field: "email", Code: "format", Message: "invalid email"})

	if len(base.Fields) != 0 {
		t.Fatal("WithFields mutated its receiver")
	}
	if len(got.Fields) != 1 || got.Fields[0].Field != "email" {
		t.Fatalf("unexpected fields: %+v", got.Fields)
	}
}
