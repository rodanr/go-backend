package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/tx"
	"example.com/go-backend/internal/platform/webhook"
)

var (
	secret   = []byte("0123456789abcdef-test-secret")
	signedAt = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
)

func sign(ts time.Time, id, typ, body string) string {
	mac := hmac.New(sha256.New, secret)
	for _, part := range []string{strconv.FormatInt(ts.Unix(), 10), id, typ} {
		mac.Write([]byte(part + "\n"))
	}
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestNewHMACVerifierValidatesItsConfiguration(t *testing.T) {
	t.Parallel()
	if _, err := webhook.NewHMACVerifier([]byte("short"), "S", "TS", "I", "T", clock.Fixed(signedAt)); err == nil {
		t.Fatal("a short secret must be refused")
	}
	if _, err := webhook.NewHMACVerifier(secret, "", "TS", "I", "T", clock.Fixed(signedAt)); err == nil {
		t.Fatal("missing header names must be refused")
	}
	if _, err := webhook.NewHMACVerifier(secret, "S", "TS", "I", "T", nil); err == nil {
		t.Fatal("a clock is required")
	}
}

func TestProviderNamesMustBePlainSlugs(t *testing.T) {
	t.Parallel()
	v, _ := webhook.NewHMACVerifier(secret, "X-Signature", "X-Timestamp", "X-Event-Id", "X-Event-Type", clock.Fixed(signedAt))
	for _, name := range []string{"", "Has Space", "{id}", "a/b", "UPPER", strings.Repeat("a", 51), "-lead"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("provider %q must be refused at registration", name)
				}
			}()
			webhook.NewRegistry().Add(name, v)
		}()
	}
	webhook.NewRegistry().Add("stripe", v)
	webhook.NewRegistry().Add("acme-pay_2", v)
}

type noopWebhookStore struct{}

func (noopWebhookStore) RecordOnce(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (noopWebhookStore) MarkProcessed(context.Context, string, string) error { return nil }

func (noopWebhookStore) PurgeBefore(context.Context, time.Duration, int) (int, error) { return 0, nil }

type noopEnqueuer struct{}

func (noopEnqueuer) Enqueue(context.Context, jobs.Args, *jobs.InsertOpts) error   { return nil }
func (noopEnqueuer) EnqueueTx(context.Context, jobs.Args, *jobs.InsertOpts) error { return nil }

func TestOnlyABoundedNumberOfDeliveriesAreBufferedAtOnce(t *testing.T) {
	t.Parallel()
	v, _ := webhook.NewHMACVerifier(secret, "X-Signature", "X-Timestamp", "X-Event-Id", "X-Event-Type", clock.Fixed(signedAt))
	reg := webhook.NewRegistry()
	reg.Add("acme", v)
	mux := http.NewServeMux()
	log := slog.New(slog.DiscardHandler)
	reg.Mount(mux, tx.Noop{}, noopWebhookStore{}, noopEnqueuer{}, httpx.NewResponder(log), log)

	release := reg.HoldAllReceivers()
	defer release()

	body := `{}`
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/acme", strings.NewReader(body))
	req.Header.Set("X-Signature", sign(signedAt, "evt_1", "invoice.paid", body))
	req.Header.Set("X-Timestamp", strconv.FormatInt(signedAt.Unix(), 10))
	req.Header.Set("X-Event-Id", "evt_1")
	req.Header.Set("X-Event-Type", "invoice.paid")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q: a full receiver must ask the sender to retry", rec.Code, rec.Header().Get("Retry-After"))
	}
}
