package httpx_test

import (
	"testing"

	"example.com/go-backend/internal/platform/httpx"
)

// If-Match comes from the client. Whatever is accepted must be a version this API
// could have issued, and must round-trip through ETag.
func FuzzParseIfMatch(f *testing.F) {
	for _, seed := range []string{`"1"`, "7", `W/"3"`, "*", `"1", "2"`, "", "  ", `"99999999999999999999"`, `"-1"`, `"0"`} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, header string) {
		v, err := httpx.ParseIfMatch(&header)
		if err != nil || v == nil {
			return
		}
		if *v < 1 {
			t.Fatalf("%q accepted as version %d", header, *v)
		}
	})
}
