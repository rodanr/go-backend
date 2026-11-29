package webhook_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/webhook"
)

// Verify sees attacker-controlled headers and body. Nothing but a delivery
// signed with the secret may be accepted, and nothing may panic.
func FuzzVerify(f *testing.F) {
	v, err := webhook.NewHMACVerifier(secret, "X-Signature", "X-Timestamp", "X-Event-Id", "X-Event-Type", clock.Fixed(signedAt))
	if err != nil {
		f.Fatal(err)
	}
	f.Add("sha256=zz", "1", "evt", "type", "body")
	f.Add("", "", "", "", "")
	f.Add(sign(signedAt, "evt_1", "invoice.paid", "{}"), "1763460000", "evt_1", "invoice.paid", "{}")
	f.Fuzz(func(t *testing.T, sig, ts, id, typ, body string) {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
		req.Header.Set("X-Signature", sig)
		req.Header.Set("X-Timestamp", ts)
		req.Header.Set("X-Event-Id", id)
		req.Header.Set("X-Event-Type", typ)
		event, err := v.Verify(req, []byte(body))
		if err != nil {
			return
		}
		// Accepted: it must be a real signature over exactly these fields.
		seconds, err := strconv.ParseInt(ts, 10, 64)
		if err != nil {
			t.Fatalf("accepted a timestamp %q that is not a number", ts)
		}
		want := strings.TrimPrefix(sign(time.Unix(seconds, 0), event.ID, event.Type, body), "sha256=")
		if !strings.EqualFold(strings.TrimPrefix(sig, "sha256="), want) {
			t.Fatalf("accepted signature %q for (%q, %q, %q): not the HMAC of those fields", sig, ts, id, typ)
		}
	})
}
