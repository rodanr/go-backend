package ids_test

import (
	"testing"

	"example.com/go-backend/internal/platform/ids"
)

func TestNewIsUniqueAndTimeOrdered(t *testing.T) {
	t.Parallel()

	prev := ids.New()
	for range 1000 {
		next := ids.New()
		if next == prev {
			t.Fatal("duplicate id")
		}
		if next.Compare(prev) <= 0 {
			t.Fatal("ids must be monotonically increasing within a process")
		}
		prev = next
	}
}

func TestParseRoundTrip(t *testing.T) {
	t.Parallel()

	id := ids.New()
	got, err := ids.Parse(id.String())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got != id {
		t.Fatalf("round trip mismatch: %s != %s", got, id)
	}
	if _, err := ids.Parse("not-a-uuid"); err == nil {
		t.Fatal("expected error for malformed id")
	}
}
