package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/webhook"
	"example.com/go-backend/internal/testutil"
)

var secret = []byte("0123456789abcdef-test-secret")

var signedAt = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

// sign signs exactly what the verifier expects: timestamp, id, type and body.
func sign(ts time.Time, id, typ, body string) string {
	mac := hmac.New(sha256.New, secret)
	for _, part := range []string{strconv.FormatInt(ts.Unix(), 10), id, typ} {
		mac.Write([]byte(part + "\n"))
	}
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type harness struct {
	pool   *pgxpool.Pool
	reg    *webhook.Registry
	server http.Handler
	mu     sync.Mutex
	seen   []webhook.Event
}

func (h *harness) events() []webhook.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]webhook.Event(nil), h.seen...)
}

// start builds the real stack. With workers=false it is insert-only so tests can
// inspect the queue; with workers=true accepted events are processed.
func start(t *testing.T, workers bool, handler func(context.Context, webhook.Event) error) *harness {
	t.Helper()
	pool := testutil.NewDB(t)
	h := &harness{pool: pool}
	log := slog.New(slog.DiscardHandler)

	verifier, err := webhook.NewHMACVerifier(secret, "X-Signature", "X-Timestamp", "X-Event-Id", "X-Event-Type", clock.Fixed(signedAt))
	if err != nil {
		t.Fatal(err)
	}
	reg := webhook.NewRegistry()
	h.reg = reg
	reg.Add("acme", verifier)
	reg.Handle("acme", "invoice.paid", func(ctx context.Context, e webhook.Event) error {
		if handler != nil {
			if err := handler(ctx, e); err != nil {
				return err
			}
		}
		h.mu.Lock()
		h.seen = append(h.seen, e)
		h.mu.Unlock()
		return nil
	})

	jobReg := jobs.NewRegistry()
	reg.RegisterJobs(jobReg, pool, log)
	client := jobs.NewClient()
	n := 0
	if workers {
		n = 2
	}
	runner, err := jobs.New(pool, client, jobReg, jobs.Config{Log: log, Workers: n, PollInterval: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if workers {
		svc := runner.Service()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- svc.Start(ctx) }()
		t.Cleanup(func() {
			cancel()
			stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			_ = svc.Stop(stopCtx)
			if err := <-done; err != nil {
				t.Errorf("runner exited with error: %v", err)
			}
		})
	}

	mux := http.NewServeMux()
	reg.Mount(mux, pool, client, httpx.NewResponder(log), log)
	h.server = mux
	return h
}

// post sends a correctly timestamped delivery.
func (h *harness) post(body, signature, id, typ string) *httptest.ResponseRecorder {
	return h.postAt(body, signature, id, typ, signedAt)
}

func (h *harness) postAt(body, signature, id, typ string, ts time.Time) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/acme", strings.NewReader(body))
	if signature != "" {
		req.Header.Set("X-Signature", signature)
	}
	req.Header.Set("X-Timestamp", strconv.FormatInt(ts.Unix(), 10))
	req.Header.Set("X-Event-Id", id)
	req.Header.Set("X-Event-Type", typ)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	return rec
}

func (h *harness) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestValidDeliveryIsRecordedQueuedAndAcknowledged(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{"amount":1200}`

	rec := h.post(body, sign(signedAt, "evt_1", "invoice.paid", body), "evt_1", "invoice.paid")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if n := h.count(t, `SELECT count(*) FROM webhook_events WHERE provider='acme' AND event_id='evt_1'`); n != 1 {
		t.Fatalf("recorded = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 1 {
		t.Fatalf("queued jobs = %d", n)
	}
}

func TestForgedMissingAndTamperedSignaturesAreRejectedWithoutTrace(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{"amount":1200}`

	for name, sig := range map[string]string{
		"missing":                       "",
		"wrong secret":                  "sha256=" + strings.Repeat("ab", 32),
		"not hex":                       "sha256=zzzz",
		"signature of a different body": sign(signedAt, "evt_x", "invoice.paid", `{"amount":1}`),
	} {
		rec := h.post(body, sig, "evt_x", "invoice.paid")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM webhook_events`); n != 0 {
		t.Fatalf("%d events recorded from unauthenticated requests", n)
	}
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 0 {
		t.Fatalf("%d jobs queued from unauthenticated requests", n)
	}
}

func TestProviderRetriesAreAcknowledgedButProcessedOnce(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{"amount":1200}`

	for range 3 {
		if rec := h.post(body, sign(signedAt, "evt_dup", "invoice.paid", body), "evt_dup", "invoice.paid"); rec.Code != http.StatusOK {
			t.Fatalf("a retried delivery must still be acknowledged, got %d", rec.Code)
		}
	}

	if n := h.count(t, `SELECT count(*) FROM webhook_events`); n != 1 {
		t.Fatalf("recorded = %d, want 1", n)
	}
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 1 {
		t.Fatalf("jobs = %d, want exactly one for three deliveries", n)
	}
}

func TestConcurrentDuplicateDeliveriesQueueOneJob(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{"amount":1200}`

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { h.post(body, sign(signedAt, "evt_race", "invoice.paid", body), "evt_race", "invoice.paid") })
	}
	wg.Wait()

	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 1 {
		t.Fatalf("jobs = %d, want 1 even under concurrent retries", n)
	}
}

func TestOversizedBodiesAreRefused(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := strings.Repeat("x", 2<<20)

	rec := h.post(body, sign(signedAt, "evt_big", "invoice.paid", body), "evt_big", "invoice.paid")

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestOnlyPostIsAccepted(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/webhooks/acme", nil)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	testutil.Eventually(t, what, cond)
}

func TestAcceptedEventIsProcessedByItsHandlerAndMarkedProcessed(t *testing.T) {
	t.Parallel()
	h := start(t, true, nil)
	body := `{"amount":1200}`

	h.post(body, sign(signedAt, "evt_ok", "invoice.paid", body), "evt_ok", "invoice.paid")

	eventually(t, "the handler", func() bool { return len(h.events()) == 1 })
	if got := h.events()[0]; got.ID != "evt_ok" || got.Type != "invoice.paid" {
		t.Fatalf("event = %+v", got)
	}
	eventually(t, "processed_at", func() bool {
		return h.count(t, `SELECT count(*) FROM webhook_events WHERE event_id='evt_ok' AND processed_at IS NOT NULL`) == 1
	})
}

func TestUnhandledEventTypesAreAcknowledgedAndIgnored(t *testing.T) {
	t.Parallel()
	h := start(t, true, nil)
	body := `{}`

	if rec := h.post(body, sign(signedAt, "evt_other", "something.else", body), "evt_other", "something.else"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	eventually(t, "processed_at for an ignored event", func() bool {
		return h.count(t, `SELECT count(*) FROM webhook_events WHERE event_id='evt_other' AND processed_at IS NOT NULL`) == 1
	})
	if len(h.events()) != 0 {
		t.Fatal("no handler is registered for that type")
	}
}

func TestFailingHandlerIsRetried(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	h := start(t, true, func(context.Context, webhook.Event) error {
		if attempts.Add(1) == 1 {
			return errors.New("provider API timed out")
		}
		return nil
	})
	body := `{}`

	h.post(body, sign(signedAt, "evt_retry", "invoice.paid", body), "evt_retry", "invoice.paid")

	eventually(t, "the retried handler to succeed", func() bool { return len(h.events()) == 1 })
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d", attempts.Load())
	}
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

func TestTheSignatureCoversTheEventIdentityAndTimestamp(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{"amount":1200}`
	sig := sign(signedAt, "evt_real", "invoice.paid", body)

	// Someone who captured one valid delivery replays it with a fresh id, or
	// another type, hoping to bypass deduplication or pick another handler.
	if rec := h.post(body, sig, "evt_forged", "invoice.paid"); rec.Code != http.StatusUnauthorized {
		t.Errorf("a changed event id: status %d, want 401", rec.Code)
	}
	if rec := h.post(body, sig, "evt_real", "customer.deleted"); rec.Code != http.StatusUnauthorized {
		t.Errorf("a changed event type: status %d, want 401", rec.Code)
	}
	if rec := h.postAt(body, sig, "evt_real", "invoice.paid", signedAt.Add(time.Second)); rec.Code != http.StatusUnauthorized {
		t.Errorf("a changed timestamp: status %d, want 401", rec.Code)
	}
	if n := h.count(t, `SELECT count(*) FROM webhook_events`); n != 0 {
		t.Fatalf("%d events recorded from forged deliveries", n)
	}
	if rec := h.post(body, sig, "evt_real", "invoice.paid"); rec.Code != http.StatusOK {
		t.Fatalf("the genuine delivery must still be accepted: %d", rec.Code)
	}
}

func TestStaleAndFutureTimestampsAreRejected(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{}`

	for name, ts := range map[string]time.Time{
		"six minutes old":       signedAt.Add(-6 * time.Minute),
		"months old (a replay)": signedAt.Add(-90 * 24 * time.Hour),
		"from the future":       signedAt.Add(6 * time.Minute),
	} {
		if rec := h.postAt(body, sign(ts, "evt_t", "invoice.paid", body), "evt_t", "invoice.paid", ts); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
	}
	ok := signedAt.Add(-4 * time.Minute)
	if rec := h.postAt(body, sign(ok, "evt_t", "invoice.paid", body), "evt_t", "invoice.paid", ok); rec.Code != http.StatusOK {
		t.Errorf("inside the tolerance: status %d", rec.Code)
	}
}

// Event types contain dots ("invoice.paid"), so a "."-joined message would let
// an attacker who captured one delivery move the id/type boundary and replay it
// as a different event with the same signature.
func TestMovingTheBoundaryBetweenIdAndTypeInvalidatesTheSignature(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{}`
	sig := sign(signedAt, "evt_1.invoice", "paid", body) // captured: id "evt_1.invoice", type "paid"

	if rec := h.post(body, sig, "evt_1", "invoice.paid"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("re-split id/type: status %d, want 401", rec.Code)
	}
	if n := h.count(t, `SELECT count(*) FROM webhook_events`); n != 0 {
		t.Fatalf("%d events recorded from a re-split delivery", n)
	}
}

func TestControlCharactersInTheEventIdentityAreRefused(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	body := `{}`

	for _, id := range []string{"evt\n1", "evt\x001", "evt\r1"} {
		if rec := h.post(body, sign(signedAt, id, "invoice.paid", body), id, "invoice.paid"); rec.Code != http.StatusUnauthorized {
			t.Errorf("id %q: status %d, want 401", id, rec.Code)
		}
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

// Bodies are buffered before their signature can be checked, and anyone can send
// one: only a bounded number are read at a time.
func TestOnlyABoundedNumberOfDeliveriesAreBufferedAtOnce(t *testing.T) {
	t.Parallel()
	h := start(t, false, nil)
	release := h.reg.HoldAllReceivers()
	defer release()

	body := `{}`
	rec := h.post(body, sign(signedAt, "evt_1", "invoice.paid", body), "evt_1", "invoice.paid")

	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q: a full receiver must ask the sender to retry", rec.Code, rec.Header().Get("Retry-After"))
	}
}
