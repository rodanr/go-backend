package httpx

import (
	"bytes"
	"io"
	"net/http"
	"time"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/idempotency"
)

// IdempotencyHeader is the HTTP header carrying a client-generated retry key.
const IdempotencyHeader = "Idempotency-Key"

func replayHeaders() []string { return []string{"Content-Type", "Location", "ETag"} }

// Idempotency makes opted-in routes safe to retry when the client supplies an
// Idempotency-Key header. It must run INSIDE ValidateAndAuthenticate so
// authctx.Principal is populated and invalid requests are rejected first.
func Idempotency(store idempotency.Store, clk clock.Clock, leaseTTL time.Duration, routes map[string]bool, resp *Responder) Middleware {
	if leaseTTL <= 0 {
		leaseTTL = 45 * time.Second
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawKey := r.Header.Get(IdempotencyHeader)
			if rawKey == "" || !routes[r.Method+" "+r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}
			key, err := idempotency.ParseKey(rawKey)
			if err != nil {
				resp.Error(w, r, err)
				return
			}
			principal, ok := authctx.From(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}

			body, err := io.ReadAll(r.Body)
			if err != nil {
				resp.RequestDecodeError(w, r, err)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			reqHash := idempotency.HashRequest(r.Method, r.URL.Path, body)

			now := clk.Now()
			state, cached, err := store.Acquire(r.Context(), principal.UserID, key, reqHash, now.Add(leaseTTL), now)
			if err != nil {
				resp.Error(w, r, err)
				return
			}
			switch state {
			case idempotency.StateCompleted:
				for k, v := range cached.Headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(cached.Status)
				_, _ = w.Write(cached.Body) //nolint:gosec // G705: replays our own previously produced API response with allowlisted headers
				return
			case idempotency.StateMismatch:
				resp.Status(w, r, http.StatusUnprocessableEntity, idempotency.CodeKeyMismatch,
					"Idempotency-Key was already used with a different request payload")
				return
			case idempotency.StateInProgress:
				resp.Status(w, r, http.StatusConflict, idempotency.CodeInProgress,
					"a request with this Idempotency-Key is already in progress")
				return
			case idempotency.StateAcquired:
				// Proceed and capture the response.
			}

			capW := &captureWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(capW, r)

			if capW.status >= http.StatusInternalServerError || capW.overflowed {
				_ = store.Release(r.Context(), principal.UserID, key)
				return
			}
			hdrs := map[string]string{}
			for _, h := range replayHeaders() {
				if v := w.Header().Get(h); v != "" {
					hdrs[h] = v
				}
			}
			_ = store.Complete(r.Context(), principal.UserID, key, idempotency.Record{
				Status:  capW.status,
				Headers: hdrs,
				Body:    capW.buf.Bytes(),
			}, clk.Now())
		})
	}
}

type captureWriter struct {
	http.ResponseWriter
	status     int
	wroteHdr   bool
	buf        bytes.Buffer
	overflowed bool
}

func (c *captureWriter) WriteHeader(code int) {
	if !c.wroteHdr {
		c.status = code
		c.wroteHdr = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if !c.wroteHdr {
		c.wroteHdr = true
	}
	if !c.overflowed && c.buf.Len()+len(p) <= idempotency.MaxResponseBytes {
		_, _ = c.buf.Write(p)
	} else {
		c.overflowed = true
	}
	return c.ResponseWriter.Write(p)
}
