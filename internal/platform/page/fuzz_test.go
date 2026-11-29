package page_test

import (
	"testing"

	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/page"
)

// A cursor comes straight from the query string: anything may arrive, and what
// decodes must be exactly what Encode produced.
func FuzzDecodeCursor(f *testing.F) {
	f.Add(page.Encode(ids.New()))
	for _, seed := range []string{"", "!!!", "djE6", "djE6bm90LWEtdXVpZA", "djE6MDAwMDAwMDAtMDAwMC0wMDAwLTAwMDAtMDAwMDAwMDAwMDAw"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, cursor string) {
		id, err := page.Decode(cursor)
		if err != nil {
			return
		}
		if page.Encode(id) != cursor {
			// Different spellings of one id must not all be accepted: only the exact
			// form Encode makes.
			t.Fatalf("cursor %q decoded to %s, which encodes differently", cursor, id)
		}
	})
}
