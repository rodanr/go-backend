package idempotency_test

import (
	"testing"

	"example.com/go-backend/internal/platform/idempotency"
)

func FuzzParseKey(f *testing.F) {
	f.Add("")
	f.Add("0194f000-0000-7000-8000-000000000001")
	f.Add("bad key\r\n")
	f.Add("x")
	f.Fuzz(func(t *testing.T, raw string) {
		got, err := idempotency.ParseKey(raw)
		if err != nil {
			return
		}
		if got != raw || len(got) == 0 || len(got) > idempotency.MaxKeyLength {
			t.Fatalf("invalid accepted key %q", got)
		}
		for i := range len(got) {
			if got[i] < 0x21 || got[i] > 0x7e {
				t.Fatalf("control or non-ASCII byte 0x%x accepted in %q", got[i], got)
			}
		}
	})
}
