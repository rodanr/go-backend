package httpx_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/idempotency"
	"example.com/go-backend/internal/platform/ids"
)

func TestIdempotencyMiddlewareReplaysDetectsMismatchAndReleasesOn5xx(t *testing.T) {
	t.Parallel()

	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	store := idempotency.NewMemoryStore()
	resp := httpx.NewResponder(slog.New(slog.DiscardHandler))
	routes := map[string]bool{"POST /v1/notes": true}

	var calls atomic.Int32
	var failNext atomic.Bool
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		if failNext.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":500}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"1"`)
		w.Header().Set("Location", "/v1/notes/1")
		w.Header().Set("Set-Cookie", "secret=never-replay")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"call":` + string(rune('0'+n)) + `}`))
	})

	principal := authctx.Principal{UserID: ids.New(), SessionID: ids.New()}
	mw := httpx.Chain(inner,
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := authctx.WithPrincipal(r.Context(), principal)
				next.ServeHTTP(w, r.WithContext(ctx))
			})
		},
		httpx.Idempotency(store, clk, 30*time.Second, routes, resp),
	)

	send := func(key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/notes", strings.NewReader(body))
		if key != "" {
			req.Header.Set(httpx.IdempotencyHeader, key)
		}
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		return rec
	}

	// First call executes and caches response.
	r1 := send("key-1", `{"title":"a"}`)
	if r1.Code != http.StatusCreated || calls.Load() != 1 {
		t.Fatalf("r1 status=%d calls=%d", r1.Code, calls.Load())
	}
	// Identical retry replays exact body & allowlisted headers without calling inner.
	r2 := send("key-1", `{"title":"a"}`)
	if r2.Code != http.StatusCreated || calls.Load() != 1 || r2.Body.String() != r1.Body.String() ||
		r2.Header().Get("ETag") != `"1"` || r2.Header().Get("Set-Cookie") != "" {
		t.Fatalf("replay mismatch: status=%d calls=%d body=%s etag=%q cookie=%q",
			r2.Code, calls.Load(), r2.Body.String(), r2.Header().Get("ETag"), r2.Header().Get("Set-Cookie"))
	}
	// Different payload with same key -> 422.
	r3 := send("key-1", `{"title":"different"}`)
	if r3.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatch status=%d, want 422", r3.Code)
	}
	// Invalid key format -> 422.
	rBad := send("bad key\r\n", `{"title":"a"}`)
	if rBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad key status=%d, want 422", rBad.Code)
	}
	// 5xx releases key so retry executes again.
	failNext.Store(true)
	r500 := send("key-retry", `{"title":"b"}`)
	if r500.Code != http.StatusInternalServerError {
		t.Fatalf("5xx status=%d", r500.Code)
	}
	failNext.Store(false)
	rOK := send("key-retry", `{"title":"b"}`)
	if rOK.Code != http.StatusCreated || calls.Load() != 3 {
		t.Fatalf("after 5xx retry status=%d calls=%d, want 201 and 3", rOK.Code, calls.Load())
	}
}
