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

	"example.com/go-backend/internal/infra/postgres"
	pgwebhook "example.com/go-backend/internal/infra/postgres/webhook"
	"example.com/go-backend/internal/infra/river"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/webhook"
	"example.com/go-backend/internal/testutil"
)

var (
	webhookSecret   = []byte("0123456789abcdef-test-secret")
	webhookSignedAt = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
)

func signWebhook(ts time.Time, id, typ, body string) string {
	mac := hmac.New(sha256.New, webhookSecret)
	for _, part := range []string{strconv.FormatInt(ts.Unix(), 10), id, typ} {
		mac.Write([]byte(part + "\n"))
	}
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type webhookHarness struct {
	pool   *pgxpool.Pool
	reg    *webhook.Registry
	server http.Handler
	mu     sync.Mutex
	seen   []webhook.Event
}

func (h *webhookHarness) events() []webhook.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]webhook.Event(nil), h.seen...)
}

func startWebhook(t *testing.T, workers bool, handler func(context.Context, webhook.Event) error) *webhookHarness {
	t.Helper()
	pool := testutil.NewDB(t)
	h := &webhookHarness{pool: pool}
	log := slog.New(slog.DiscardHandler)

	verifier, err := webhook.NewHMACVerifier(webhookSecret, "X-Signature", "X-Timestamp", "X-Event-Id", "X-Event-Type", clock.Fixed(webhookSignedAt))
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

	store := pgwebhook.New(pool)
	txMgr := postgres.NewTxManager(pool)
	jobReg := jobs.NewRegistry()
	reg.RegisterJobs(jobReg, store, log)
	client := river.NewClient()
	n := 0
	if workers {
		n = 2
	}
	runner, err := river.New(pool, client, jobReg, river.Config{Log: log, Workers: n, PollInterval: 200 * time.Millisecond})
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
	reg.Mount(mux, txMgr, store, client, httpx.NewResponder(log), log)
	h.server = mux
	return h
}

func (h *webhookHarness) post(body, signature, id, typ string) *httptest.ResponseRecorder {
	return h.postAt(body, signature, id, typ, webhookSignedAt)
}

func (h *webhookHarness) postAt(body, signature, id, typ string, ts time.Time) *httptest.ResponseRecorder {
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

func (h *webhookHarness) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestValidDeliveryIsRecordedQueuedAndAcknowledged(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{"amount":1200}`
	rec := h.post(body, signWebhook(webhookSignedAt, "evt_1", "invoice.paid", body), "evt_1", "invoice.paid")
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
	h := startWebhook(t, false, nil)
	body := `{"amount":1200}`
	for name, sig := range map[string]string{
		"missing":                       "",
		"wrong secret":                  "sha256=" + strings.Repeat("ab", 32),
		"not hex":                       "sha256=zzzz",
		"signature of a different body": signWebhook(webhookSignedAt, "evt_x", "invoice.paid", `{"amount":1}`),
	} {
		if rec := h.post(body, sig, "evt_x", "invoice.paid"); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM webhook_events`); n != 0 {
		t.Fatalf("%d events recorded", n)
	}
}

func TestProviderRetriesAreAcknowledgedButProcessedOnce(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{"amount":1200}`
	for range 3 {
		if rec := h.post(body, signWebhook(webhookSignedAt, "evt_dup", "invoice.paid", body), "evt_dup", "invoice.paid"); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 1 {
		t.Fatalf("jobs = %d, want 1", n)
	}
}

func TestConcurrentDuplicateDeliveriesQueueOneJob(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{"amount":1200}`
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			h.post(body, signWebhook(webhookSignedAt, "evt_race", "invoice.paid", body), "evt_race", "invoice.paid")
		})
	}
	wg.Wait()
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind='webhook.process'`); n != 1 {
		t.Fatalf("jobs = %d, want 1", n)
	}
}

func TestOversizedBodiesAreRefused(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := strings.Repeat("x", 2<<20)
	if rec := h.post(body, signWebhook(webhookSignedAt, "evt_big", "invoice.paid", body), "evt_big", "invoice.paid"); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestOnlyPostIsAccepted(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/webhooks/acme", nil)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAcceptedEventIsProcessedByItsHandlerAndMarkedProcessed(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, true, nil)
	body := `{"amount":1200}`
	h.post(body, signWebhook(webhookSignedAt, "evt_ok", "invoice.paid", body), "evt_ok", "invoice.paid")
	testutil.Eventually(t, "the handler", func() bool { return len(h.events()) == 1 })
	testutil.Eventually(t, "processed_at", func() bool {
		return h.count(t, `SELECT count(*) FROM webhook_events WHERE event_id='evt_ok' AND processed_at IS NOT NULL`) == 1
	})
}

func TestUnhandledEventTypesAreAcknowledgedAndIgnored(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, true, nil)
	body := `{}`
	if rec := h.post(body, signWebhook(webhookSignedAt, "evt_other", "something.else", body), "evt_other", "something.else"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	testutil.Eventually(t, "processed_at", func() bool {
		return h.count(t, `SELECT count(*) FROM webhook_events WHERE event_id='evt_other' AND processed_at IS NOT NULL`) == 1
	})
}

func TestFailingHandlerIsRetried(t *testing.T) {
	t.Parallel()
	var attempts atomic.Int32
	h := startWebhook(t, true, func(context.Context, webhook.Event) error {
		if attempts.Add(1) == 1 {
			return errors.New("provider API timed out")
		}
		return nil
	})
	body := `{}`
	h.post(body, signWebhook(webhookSignedAt, "evt_retry", "invoice.paid", body), "evt_retry", "invoice.paid")
	testutil.Eventually(t, "retried handler", func() bool { return len(h.events()) == 1 })
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d", attempts.Load())
	}
}

func TestTheSignatureCoversTheEventIdentityAndTimestamp(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{"amount":1200}`
	sig := signWebhook(webhookSignedAt, "evt_real", "invoice.paid", body)
	if rec := h.post(body, sig, "evt_forged", "invoice.paid"); rec.Code != http.StatusUnauthorized {
		t.Errorf("changed event id: %d", rec.Code)
	}
	if rec := h.post(body, sig, "evt_real", "customer.deleted"); rec.Code != http.StatusUnauthorized {
		t.Errorf("changed event type: %d", rec.Code)
	}
	if rec := h.postAt(body, sig, "evt_real", "invoice.paid", webhookSignedAt.Add(time.Second)); rec.Code != http.StatusUnauthorized {
		t.Errorf("changed timestamp: %d", rec.Code)
	}
	if rec := h.post(body, sig, "evt_real", "invoice.paid"); rec.Code != http.StatusOK {
		t.Fatalf("genuine delivery: %d", rec.Code)
	}
}

func TestStaleAndFutureTimestampsAreRejected(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{}`
	for name, ts := range map[string]time.Time{
		"six minutes old": webhookSignedAt.Add(-6 * time.Minute),
		"months old":      webhookSignedAt.Add(-90 * 24 * time.Hour),
		"from the future": webhookSignedAt.Add(6 * time.Minute),
	} {
		if rec := h.postAt(body, signWebhook(ts, "evt_t", "invoice.paid", body), "evt_t", "invoice.paid", ts); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
}

func TestMovingTheBoundaryBetweenIdAndTypeInvalidatesTheSignature(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{}`
	sig := signWebhook(webhookSignedAt, "evt_1.invoice", "paid", body)
	if rec := h.post(body, sig, "evt_1", "invoice.paid"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("re-split id/type: status %d, want 401", rec.Code)
	}
}

func TestControlCharactersInTheEventIdentityAreRefused(t *testing.T) {
	t.Parallel()
	h := startWebhook(t, false, nil)
	body := `{}`
	for _, id := range []string{"evt\n1", "evt\x001", "evt\r1"} {
		if rec := h.post(body, signWebhook(webhookSignedAt, id, "invoice.paid", body), id, "invoice.paid"); rec.Code != http.StatusUnauthorized {
			t.Errorf("id %q: status %d", id, rec.Code)
		}
	}
}
