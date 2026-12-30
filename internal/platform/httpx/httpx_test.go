package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/httpx"
	"example.com/go-backend/internal/platform/ids"
	"example.com/go-backend/internal/platform/logging"
	"example.com/go-backend/internal/platform/ratelimit"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestChainRunsFirstMiddlewareOutermost(t *testing.T) {
	t.Parallel()

	var order []string
	mw := func(name string) httpx.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		order = append(order, "handler")
	}), mw("a"), mw("b"))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if got := strings.Join(order, ","); got != "a,b,handler" {
		t.Fatalf("order = %s", got)
	}
}

func TestRequestID(t *testing.T) {
	t.Parallel()

	valid := ids.New().String()
	tests := []struct {
		name    string
		inbound string
		keep    bool
	}{
		{"valid inbound id is kept", valid, true},
		{"missing id is generated", "", false},
		{"malicious id is replaced", "x\nforged=log line", false},
		{"non-canonical form is replaced by the canonical one", "{" + valid + "}", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var seen string
			h := httpx.RequestIDMiddleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = httpx.RequestID(r.Context())
			}))
			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			if tt.inbound != "" {
				req.Header.Set(httpx.RequestIDHeader, tt.inbound)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if _, err := ids.Parse(seen); err != nil {
				t.Fatalf("request id %q is not a UUID", seen)
			}
			if tt.keep && seen != tt.inbound {
				t.Fatalf("inbound id should be kept: %q", seen)
			}
			if !tt.keep && tt.inbound != "" && seen == tt.inbound {
				t.Fatal("untrusted id must be replaced")
			}
			if strings.ContainsAny(seen, "{}:") || len(seen) != 36 {
				t.Fatalf("request id %q is not in canonical form", seen)
			}
			if rec.Header().Get(httpx.RequestIDHeader) != seen {
				t.Fatal("response header must echo the request id")
			}
		})
	}
}

func TestResponderMapsKindsToStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"not found", errs.ErrNotFound, http.StatusNotFound, errs.CodeNotFound},
		{"unauthenticated", errs.ErrUnauthenticated, http.StatusUnauthorized, errs.CodeUnauthenticated},
		{"forbidden", errs.ErrForbidden, http.StatusForbidden, errs.CodeForbidden},
		{"version mismatch is 412", errs.ErrVersionMismatch, http.StatusPreconditionFailed, errs.CodeVersionMismatch},
		{"missing precondition is 428", errs.ErrPreconditionRequired, http.StatusPreconditionRequired, errs.CodePreconditionRequired},
		{"conflict", errs.ErrConflict, http.StatusConflict, errs.CodeConflict},
		{"rate limited", errs.ErrRateLimited, http.StatusTooManyRequests, errs.CodeRateLimited},
		{"unavailable", errs.ErrUnavailable, http.StatusServiceUnavailable, errs.CodeUnavailable},
		{"timeout", errs.ErrTimeout, http.StatusGatewayTimeout, errs.CodeTimeout},
		{"a deadline error from any layer is a timeout", errors.Join(errors.New("query notes"), context.DeadlineExceeded), http.StatusGatewayTimeout, errs.CodeTimeout},
		{"invalid", errs.Invalid("notes.title_empty", "title is required"), http.StatusUnprocessableEntity, "notes.title_empty"},
		{"unknown error is internal", errors.New("db exploded"), http.StatusInternalServerError, errs.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resp := httpx.NewResponder(discardLogger())
			rec := httptest.NewRecorder()
			resp.Error(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil), tt.err)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); ct != httpx.ProblemContentType {
				t.Fatalf("content type = %q", ct)
			}
			var p httpx.Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatalf("invalid problem body: %v", err)
			}
			if p.Code != tt.wantCode || p.Status != tt.wantStatus {
				t.Fatalf("problem = %+v", p)
			}
		})
	}
}

func TestResponderNeverLeaksInternalCause(t *testing.T) {
	t.Parallel()

	resp := httpx.NewResponder(discardLogger())
	rec := httptest.NewRecorder()
	resp.Error(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil), errors.New("password=hunter2 in query"))

	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("internal cause leaked: %s", rec.Body.String())
	}
}

func TestResponderIncludesRequestIDAndFields(t *testing.T) {
	t.Parallel()

	resp := httpx.NewResponder(discardLogger())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
	req = req.WithContext(httpx.WithRequestID(req.Context(), "req-42"))
	rec := httptest.NewRecorder()

	resp.Error(rec, req, errs.Invalid(errs.CodeInvalidRequest, "bad", errs.FieldError{Field: "email", Code: "format", Message: "invalid"}))

	var p httpx.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.RequestID != "req-42" || len(p.Errors) != 1 || p.Errors[0].Field != "email" {
		t.Fatalf("problem = %+v", p)
	}
}

func TestRecoverReturns500AndLogsStack(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	log := logging.New(&logs, logging.Options{Level: slog.LevelDebug})
	h := httpx.Recover(log, httpx.NewResponder(log))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("kaboom")
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "kaboom") {
		t.Fatal("panic value must not reach the client")
	}
	if !strings.Contains(logs.String(), "kaboom") || !strings.Contains(logs.String(), "stack") {
		t.Fatalf("panic should be logged with a stack: %s", logs.String())
	}
}

func TestRecoverDoesNotAppendToAResponseThatAlreadyStarted(t *testing.T) {
	t.Parallel()

	h := httpx.Recover(discardLogger(), httpx.NewResponder(discardLogger()))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("partial"))
		panic("late failure")
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Code != http.StatusAccepted || rec.Body.String() != "partial" {
		t.Fatalf("status %d body %q: a second body must not be glued onto a started response", rec.Code, rec.Body.String())
	}
}

func TestRecoverRepanicsOnAbortHandler(t *testing.T) {
	t.Parallel()

	h := httpx.Recover(discardLogger(), httpx.NewResponder(discardLogger()))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	defer func() {
		if recover() != http.ErrAbortHandler { //nolint:errorlint // sentinel panic value
			t.Fatal("ErrAbortHandler must propagate")
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
}

func TestAccessLogUsesRoutePatternNotRawPath(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	log := logging.New(&logs, logging.Options{Level: slog.LevelInfo, JSON: true})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/notes/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	h := httpx.AccessLog(log)(mux)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/notes/secret-id-123", nil))

	var rec map[string]any
	if err := json.Unmarshal(logs.Bytes(), &rec); err != nil {
		t.Fatalf("log not JSON: %v: %s", err, logs.String())
	}
	if rec["route"] != "GET /v1/notes/{id}" || rec["status"] != float64(http.StatusTeapot) {
		t.Fatalf("record = %v", rec)
	}
	if strings.Contains(logs.String(), "secret-id-123") {
		t.Fatal("raw path leaked into the access log")
	}
}

func TestMaxBodyRejectsOversizedBodies(t *testing.T) {
	t.Parallel()

	h := httpx.MaxBody(8)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	small := httptest.NewRecorder()
	h.ServeHTTP(small, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader("tiny")))
	if small.Code != http.StatusNoContent {
		t.Fatalf("small body status = %d", small.Code)
	}

	big := httptest.NewRecorder()
	h.ServeHTTP(big, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 64))))
	if big.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("big body status = %d", big.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	httpx.SecurityHeaders(false)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers = %v", rec.Header())
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("HSTS must be off unless asked for (development serves plain HTTP)")
	}

	hsts := httptest.NewRecorder()
	httpx.SecurityHeaders(true)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
		ServeHTTP(hsts, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))
	if !strings.Contains(hsts.Header().Get("Strict-Transport-Security"), "max-age=") {
		t.Fatalf("production responses need HSTS: %v", hsts.Header())
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()

	const xff = "X-Forwarded-For"
	tests := []struct {
		name   string
		values []string // header lines, in the order they arrived
		trust  httpx.ProxyTrust
		want   string
	}{
		{"peer address by default", nil, httpx.ProxyTrust{}, "192.0.2.1"},
		{"forwarding header ignored when untrusted", []string{"203.0.113.9"}, httpx.ProxyTrust{}, "192.0.2.1"},
		{"one proxy: right-most entry", []string{"198.51.100.7, 203.0.113.9"}, httpx.ProxyTrust{Header: xff, Hops: 1}, "203.0.113.9"},
		{"two proxies: second from the right", []string{"198.51.100.7, 203.0.113.9"}, httpx.ProxyTrust{Header: xff, Hops: 2}, "198.51.100.7"},
		{"fewer entries than trusted hops falls back to peer", []string{"203.0.113.9"}, httpx.ProxyTrust{Header: xff, Hops: 2}, "192.0.2.1"},
		{"garbage header falls back to peer", []string{"not-an-ip"}, httpx.ProxyTrust{Header: xff, Hops: 1}, "192.0.2.1"},
		// A proxy that appends its own header line instead of extending the first
		// one must not let the client's line win: the last line is the proxy's.
		{"several header lines: the last one counts", []string{"1.2.3.4", "203.0.113.9"}, httpx.ProxyTrust{Header: xff, Hops: 1}, "203.0.113.9"},
		{"entries across lines count together", []string{"1.2.3.4", "198.51.100.7, 203.0.113.9"}, httpx.ProxyTrust{Header: xff, Hops: 2}, "198.51.100.7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
			req.RemoteAddr = "192.0.2.1:5555"
			for _, v := range tt.values {
				req.Header.Add(xff, v)
			}
			if got := httpx.ClientIP(req, tt.trust); got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestETagAndIfMatch(t *testing.T) {
	t.Parallel()

	if httpx.ETag(7) != `"7"` {
		t.Fatalf("ETag = %s", httpx.ETag(7))
	}
	str := func(s string) *string { return &s }
	for _, tt := range []struct {
		name   string
		in     *string
		want   int
		wantNo bool
		bad    bool
	}{
		{"absent", nil, 0, true, false},
		{"blank", str("  "), 0, true, false},
		{"quoted", str(`"3"`), 3, false, false},
		{"weak tag is refused (If-Match compares strongly)", str(`W/"4"`), 0, false, true},
		{"wildcard is not supported", str("*"), 0, false, true},
		{"bare number", str("5"), 5, false, false},
		{"garbage", str(`"abc"`), 0, false, true},
		{"zero", str(`"0"`), 0, false, true},
		{"double quoted", str(`""3""`), 0, false, true},
		{"unbalanced quote", str(`"3`), 0, false, true},
		{"plus sign", str(`"+3"`), 0, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := httpx.ParseIfMatch(tt.in)
			switch {
			case tt.bad:
				if err == nil {
					t.Fatal("expected an error")
				}
			case tt.wantNo:
				if err != nil || got != nil {
					t.Fatalf("got %v %v, want no precondition", got, err)
				}
			default:
				if err != nil || got == nil || *got != tt.want {
					t.Fatalf("got %v %v, want %d", got, err, tt.want)
				}
			}
		})
	}
}

var rateLimitStart = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

func TestRateLimitIsPerClientIPAndAnswers429WithRetryAfter(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := httpx.RateLimit(ratelimit.NewMemory(clock.NewManual(rateLimitStart)), "t", 3, time.Minute, httpx.ProxyTrust{}, httpx.NewResponder(discardLogger()))(ok)
	from := func(addr string) int {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
		req.RemoteAddr = addr + ":1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			if rec.Header().Get("Retry-After") == "" || rec.Header().Get("Content-Type") != httpx.ProblemContentType {
				t.Errorf("429 must carry Retry-After and a problem body: %v", rec.Header())
			}
		}
		return rec.Code
	}

	for i := range 3 {
		if got := from("198.51.100.1"); got != http.StatusNoContent {
			t.Fatalf("request %d = %d", i+1, got)
		}
	}
	if got := from("198.51.100.1"); got != http.StatusTooManyRequests {
		t.Fatalf("the fourth request = %d, want 429", got)
	}
	if got := from("198.51.100.2"); got != http.StatusNoContent {
		t.Fatalf("another client must have its own budget, got %d", got)
	}
}

func TestRateLimitIgnoresForgedForwardingHeadersByDefault(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := httpx.RateLimit(ratelimit.NewMemory(clock.NewManual(rateLimitStart)), "t", 1, time.Minute, httpx.ProxyTrust{}, httpx.NewResponder(discardLogger()))(ok)
	do := func(forged string) int {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
		req.RemoteAddr = "198.51.100.9:1234"
		req.Header.Set("X-Forwarded-For", forged)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	do("203.0.113.1")
	if got := do("203.0.113.2"); got != http.StatusTooManyRequests {
		t.Fatalf("rotating a spoofed X-Forwarded-For must not evade the limit, got %d", got)
	}
}

func TestRateLimitTreatsAnIPv6PrefixAsOneClient(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := httpx.RateLimit(ratelimit.NewMemory(clock.NewManual(rateLimitStart)), "t", 1, time.Minute, httpx.ProxyTrust{}, httpx.NewResponder(discardLogger()))(ok)
	from := func(remote string) int {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil)
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := from("[2001:db8:1:2::1]:4000"); got != http.StatusNoContent {
		t.Fatalf("first request = %d", got)
	}
	if got := from("[2001:db8:1:2:aaaa:bbbb:cccc:dddd]:4001"); got != http.StatusTooManyRequests {
		t.Fatalf("rotating addresses inside one /64 must not evade the limit, got %d", got)
	}
	if got := from("[2001:db8:1:3::1]:4002"); got != http.StatusNoContent {
		t.Fatalf("another /64 must have its own budget, got %d", got)
	}
}

func TestOnPrefixAppliesOnlyToMatchingPaths(t *testing.T) {
	t.Parallel()

	block := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	}
	h := httpx.OnPrefix("/v1/auth/", block)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	for path, want := range map[string]int{"/v1/auth/login": http.StatusTeapot, "/v1/notes": http.StatusNoContent, "/v1/authors": http.StatusNoContent} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s = %d, want %d", path, rec.Code, want)
		}
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Allow(context.Context, string, int, time.Duration) (bool, time.Duration, error) {
	return false, 0, errors.New("database unavailable")
}

func TestRateLimitFailsClosedWhenTheLimiterCannotDecide(t *testing.T) {
	t.Parallel()

	reached := false
	h := httpx.RateLimit(brokenLimiter{}, "t", 5, time.Minute, httpx.ProxyTrust{}, httpx.NewResponder(discardLogger()))(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", nil))

	if rec.Code != http.StatusServiceUnavailable || reached {
		t.Fatalf("status=%d reached=%v: a credential endpoint must not run unthrottled", rec.Code, reached)
	}
}

func TestTimeoutSetsADeadlineWithoutWritingAResponse(t *testing.T) {
	t.Parallel()

	var deadline time.Time
	var ok bool
	h := httpx.Timeout(2 * time.Second)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		deadline, ok = r.Context().Deadline()
	}))

	rec := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if !ok || deadline.Before(start) || deadline.After(start.Add(3*time.Second)) {
		t.Fatalf("deadline = %v (set %v), want about 2s from %v", deadline, ok, start)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("Timeout must only set a deadline, it wrote %q", rec.Body.String())
	}
}

func TestTimeoutKeepsAnEarlierDeadline(t *testing.T) {
	t.Parallel()

	parent, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	want, _ := parent.Deadline()

	var got time.Time
	h := httpx.Timeout(time.Minute)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = r.Context().Deadline()
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(parent, http.MethodGet, "/", nil))

	if !got.Equal(want) {
		t.Fatalf("deadline = %v, want the caller's earlier %v", got, want)
	}
}

// The API lives on its own mux behind a "/v1/" route of the root mux, with
// middleware in between that copies the request. The log must still name the
// real route, not the prefix route of the outer mux.
func TestAccessLogNamesTheInnerRouteBehindANestedMux(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	log := logging.New(&logs, logging.Options{Level: slog.LevelInfo, JSON: true})

	inner := http.NewServeMux()
	inner.HandleFunc("GET /v1/notes/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	root := http.NewServeMux()
	root.Handle("/v1/", httpx.Chain(inner, httpx.RouteFrom(inner), httpx.Timeout(time.Second)))
	h := httpx.AccessLog(log)(root)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/notes/abc", nil))

	var rec map[string]any
	if err := json.Unmarshal(logs.Bytes(), &rec); err != nil {
		t.Fatalf("log not JSON: %v: %s", err, logs.String())
	}
	if rec["route"] != "GET /v1/notes/{id}" {
		t.Fatalf("route = %v, want the inner route pattern", rec["route"])
	}
}

// A client that waits the advertised time must not be refused again for a
// fraction of a second: Retry-After rounds up.
func TestRetryAfterRoundsUp(t *testing.T) {
	t.Parallel()

	clk := clock.NewManual(rateLimitStart.Add(58*time.Second + 500*time.Millisecond))
	h := httpx.RateLimit(ratelimit.NewMemory(clk), "t", 1, time.Minute, httpx.ProxyTrust{}, httpx.NewResponder(discardLogger()))(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	req := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
		r.RemoteAddr = "192.0.2.1:1"
		h.ServeHTTP(rec, r)
		return rec
	}
	req()
	limited := req()

	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d", limited.Code)
	}
	if got := limited.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("Retry-After = %q, want 2 (1.5 s rounded up)", got)
	}
}

func TestACancelledRequestIsNotLoggedAsAnInternalError(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	log := logging.New(&logs, logging.Options{Level: slog.LevelInfo})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := httptest.NewRecorder()
	httpx.NewResponder(log).Error(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil), context.Canceled)

	if logs.Len() != 0 {
		t.Fatalf("a client that went away is not an error worth logging: %s", logs.String())
	}
}

func TestUnavailableTellsClientsToRetry(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	httpx.NewResponder(discardLogger()).Error(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil), errs.ErrUnavailable)

	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

type recordingObserver struct {
	route, method string
	status        int
}

func (r *recordingObserver) Observe(route, method string, status int, _ time.Duration) {
	r.route, r.method, r.status = route, method, status
}

func TestAccessLogTellsObserversTheRouteAndStatus(t *testing.T) {
	t.Parallel()

	obs := &recordingObserver{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/notes/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	httpx.AccessLog(discardLogger(), obs)(mux).ServeHTTP(httptest.NewRecorder(),
		httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/notes/abc", nil))

	if obs.route != "GET /v1/notes/{id}" || obs.method != http.MethodGet || obs.status != http.StatusTeapot {
		t.Fatalf("observed %+v: the route must be the pattern, never the raw path", obs)
	}
}
