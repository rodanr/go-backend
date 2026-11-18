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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/jobs"
	"example.com/go-backend/internal/platform/webhook"
	"example.com/go-backend/internal/testutil"
)

var secret = []byte("0123456789abcdef-test-secret")

func sign(body string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type harness struct {
	pool   *pgxpool.Pool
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

	verifier, err := webhook.NewHMACVerifier(secret, "X-Signature", "X-Event-Id", "X-Event-Type")
	if err != nil {
		t.Fatal(err)
	}
	reg := webhook.NewRegistry()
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

func (h *harness) post(body, signature, id, typ string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/webhooks/acme", strings.NewReader(body))
	if signature != "" {
		req.Header.Set("X-Signature", signature)
	}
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

	rec := h.post(body, sign(body), "evt_1", "invoice.paid")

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
		"signature of a different body": sign(`{"amount":1}`),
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
		if rec := h.post(body, sign(body), "evt_dup", "invoice.paid"); rec.Code != http.StatusOK {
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
		wg.Go(func() { h.post(body, sign(body), "evt_race", "invoice.paid") })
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

	rec := h.post(body, sign(body), "evt_big", "invoice.paid")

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
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAcceptedEventIsProcessedByItsHandlerAndMarkedProcessed(t *testing.T) {
	t.Parallel()
	h := start(t, true, nil)
	body := `{"amount":1200}`

	h.post(body, sign(body), "evt_ok", "invoice.paid")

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

	if rec := h.post(body, sign(body), "evt_other", "something.else"); rec.Code != http.StatusOK {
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

	h.post(body, sign(body), "evt_retry", "invoice.paid")

	eventually(t, "the retried handler to succeed", func() bool { return len(h.events()) == 1 })
	if attempts.Load() < 2 {
		t.Fatalf("attempts = %d", attempts.Load())
	}
}

func TestNewHMACVerifierValidatesItsConfiguration(t *testing.T) {
	t.Parallel()
	if _, err := webhook.NewHMACVerifier([]byte("short"), "S", "I", "T"); err == nil {
		t.Fatal("a short secret must be refused")
	}
	if _, err := webhook.NewHMACVerifier(secret, "", "I", "T"); err == nil {
		t.Fatal("missing header names must be refused")
	}
}
