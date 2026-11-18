package page_test

import (
	"testing"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

func TestCursorRoundTrip(t *testing.T) {
	t.Parallel()

	id := ids.New()
	got, err := page.Decode(page.Encode(id))
	if err != nil || got != id {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestDecodeRejectsGarbage(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"", "!!!", "dGVzdA", page.Encode(ids.New()) + "x"} {
		if _, err := page.Decode(bad); !errs.Is(err, page.CodeInvalidCursor) {
			t.Errorf("Decode(%q) err = %v, want invalid cursor", bad, err)
		}
	}
}

func TestLimit(t *testing.T) {
	t.Parallel()

	n := func(v int) *int { return &v }
	tests := []struct {
		name string
		in   *int
		want int
	}{
		{"default when unset", nil, 20}, {"within range", n(5), 5}, {"clamped high", n(500), 100}, {"clamped low", n(-3), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := page.Limit(tt.in, 20, 100); got != tt.want {
				t.Fatalf("got %d want %d", got, tt.want)
			}
		})
	}
}

func TestTrim(t *testing.T) {
	t.Parallel()

	items, more := page.Trim([]int{1, 2, 3}, 2)
	if len(items) != 2 || !more {
		t.Fatalf("items=%v more=%v", items, more)
	}
	items, more = page.Trim([]int{1, 2}, 2)
	if len(items) != 2 || more {
		t.Fatalf("items=%v more=%v", items, more)
	}
}
