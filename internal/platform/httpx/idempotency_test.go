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

	"github.com/getkin/kin-openapi/openapi3"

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

func TestIdempotencyReleasesOnPanicCompletesOnCancelledCtxAndMatchesRoutePatterns(t *testing.T) {
	t.Parallel()

	clk := clock.NewManual(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	store := idempotency.NewMemoryStore()
	resp := httpx.NewResponder(slog.New(slog.DiscardHandler))
	principal := authctx.Principal{UserID: ids.New(), SessionID: ids.New()}

	// Spec-driven route extraction supports parameterized paths.
	spec := &openapi3.T{
		Paths: openapi3.NewPaths(
			openapi3.WithPath("/v1/orders/{id}/confirm", &openapi3.PathItem{
				Post: &openapi3.Operation{
					Parameters: openapi3.Parameters{
						{Value: &openapi3.Parameter{Name: "Idempotency-Key", In: openapi3.ParameterInHeader}},
					},
				},
			}),
		),
	}
	routes := httpx.IdempotentRoutesFromSpec(spec)
	if !routes["POST /v1/orders/{id}/confirm"] {
		t.Fatalf("expected parameterized route from spec, got %v", routes)
	}

	var shouldPanic atomic.Bool
	var calls atomic.Int32
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("POST /v1/orders/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if shouldPanic.Load() {
			panic("boom")
		}
		// Ensure ResponseController can unwrap captureWriter.
		if rc := http.NewResponseController(w); rc == nil {
			t.Error("expected non-nil ResponseController")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	handler := httpx.Chain(apiMux,
		httpx.Recover(slog.New(slog.DiscardHandler), resp),
		httpx.RouteFrom(apiMux),
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(authctx.WithPrincipal(r.Context(), principal)))
			})
		},
		httpx.Idempotency(store, clk, 30*time.Second, routes, resp),
	)

	// 1. Panic must release the key so immediate retry succeeds (not 409).
	shouldPanic.Store(true)
	reqPanic := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqPanic.Header.Set(httpx.IdempotencyHeader, "panic-key")
	recPanic := httptest.NewRecorder()
	handler.ServeHTTP(recPanic, reqPanic)
	if recPanic.Code != http.StatusInternalServerError {
		t.Fatalf("panic status = %d, want 500", recPanic.Code)
	}

	shouldPanic.Store(false)
	reqRetry := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqRetry.Header.Set(httpx.IdempotencyHeader, "panic-key")
	recRetry := httptest.NewRecorder()
	handler.ServeHTTP(recRetry, reqRetry)
	if recRetry.Code != http.StatusCreated || calls.Load() != 2 {
		t.Fatalf("retry after panic status=%d calls=%d, want 201 and 2", recRetry.Code, calls.Load())
	}

	// 2. Query string difference with same key -> 422 mismatch.
	reqQuery := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm?dry=1", strings.NewReader(`{}`))
	reqQuery.Header.Set(httpx.IdempotencyHeader, "panic-key")
	recQuery := httptest.NewRecorder()
	handler.ServeHTTP(recQuery, reqQuery)
	if recQuery.Code != http.StatusUnprocessableEntity {
		t.Fatalf("query mismatch status = %d, want 422", recQuery.Code)
	}

	// 3. Context cancelled inside handler must still complete the key via detached ctx.
	ctx, cancel := context.WithCancel(context.Background())
	apiMuxCancel := http.NewServeMux()
	apiMuxCancel.HandleFunc("POST /v1/orders/{id}/confirm", func(w http.ResponseWriter, _ *http.Request) {
		cancel()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"committed":true}`))
	})
	hCancel := httpx.Chain(apiMuxCancel,
		httpx.RouteFrom(apiMuxCancel),
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(authctx.WithPrincipal(r.Context(), principal)))
			})
		},
		httpx.Idempotency(store, clk, 30*time.Second, routes, resp),
	)
	reqCancel := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqCancel.Header.Set(httpx.IdempotencyHeader, "cancel-key")
	hCancel.ServeHTTP(httptest.NewRecorder(), reqCancel)

	// Replaying with a fresh context must return the cached 201 response.
	reqReplay := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqReplay.Header.Set(httpx.IdempotencyHeader, "cancel-key")
	recReplay := httptest.NewRecorder()
	hCancel.ServeHTTP(recReplay, reqReplay)
	if recReplay.Code != http.StatusCreated || recReplay.Body.String() != `{"committed":true}` {
		t.Fatalf("replay after cancel status=%d body=%q", recReplay.Code, recReplay.Body.String())
	}

	// 4. Handler returning without writing a response must release the key, not cache empty 200.
	var emptyCalls atomic.Int32
	apiMuxEmpty := http.NewServeMux()
	apiMuxEmpty.HandleFunc("POST /v1/orders/{id}/confirm", func(w http.ResponseWriter, _ *http.Request) {
		if emptyCalls.Add(1) == 1 {
			return // aborted without writing header or body
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"recovered":true}`))
	})
	hEmpty := httpx.Chain(apiMuxEmpty,
		httpx.RouteFrom(apiMuxEmpty),
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(authctx.WithPrincipal(r.Context(), principal)))
			})
		},
		httpx.Idempotency(store, clk, 30*time.Second, routes, resp),
	)
	reqEmpty1 := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqEmpty1.Header.Set(httpx.IdempotencyHeader, "empty-key")
	hEmpty.ServeHTTP(httptest.NewRecorder(), reqEmpty1)

	reqEmpty2 := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/orders/123/confirm", strings.NewReader(`{}`))
	reqEmpty2.Header.Set(httpx.IdempotencyHeader, "empty-key")
	recEmpty2 := httptest.NewRecorder()
	hEmpty.ServeHTTP(recEmpty2, reqEmpty2)
	if recEmpty2.Code != http.StatusCreated || emptyCalls.Load() != 2 || recEmpty2.Body.String() != `{"recovered":true}` {
		t.Fatalf("retry after empty write status=%d calls=%d body=%q, want 201 and 2", recEmpty2.Code, emptyCalls.Load(), recEmpty2.Body.String())
	}
}
