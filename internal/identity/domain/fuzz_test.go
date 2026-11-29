package domain_test

import (
	"testing"

	"example.com/go-backend/internal/identity/domain"
)

// ParseEmail takes whatever a client sends. Whatever it accepts must be a stable,
// normalised, plain ASCII address; it must never panic.
func FuzzParseEmail(f *testing.F) {
	for _, seed := range []string{"a@b.co", " Alice@Example.COM ", "x@[1.2.3.4]", "a@b@c", "\x00@x.io", "é@x.io", `"quoted"@x.io`, "a@b.c, d@e.f"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		email, err := domain.ParseEmail(in)
		if err != nil {
			return
		}
		again, err := domain.ParseEmail(email.String())
		if err != nil || again != email {
			t.Fatalf("accepted %q as %q, which does not parse back to itself (%q, %v)", in, email, again, err)
		}
		for _, r := range email.String() {
			if r >= 0x7f || r < 0x20 {
				t.Fatalf("accepted %q with a non-ASCII or control character", in)
			}
		}
		if len(email) > domain.MaxEmailLength {
			t.Fatalf("accepted an address of %d bytes", len(email))
		}
	})
}
