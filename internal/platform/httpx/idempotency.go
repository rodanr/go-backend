package httpx

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"example.com/go-backend/internal/platform/authctx"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/idempotency"
)

// IdempotencyHeader is the HTTP header carrying a client-generated retry key.
const IdempotencyHeader = "Idempotency-Key"

const idempotencyFinalizeTimeout = 5 * time.Second

func replayHeaders() []string { return []string{"Content-Type", "Location", "ETag"} }

// IdempotentRoutesFromSpec returns the set of "<METHOD> <path>" route patterns
// whose OpenAPI operation (or path item) declares the Idempotency-Key header.
// Deriving opted-in routes from the spec keeps the contract as the single
// source of truth so newly scaffolded features work automatically.
func IdempotentRoutesFromSpec(spec *openapi3.T) map[string]bool {
	routes := map[string]bool{}
	if spec == nil || spec.Paths == nil {
		return routes
	}
	hasHeader := func(params openapi3.Parameters) bool {
		for _, ref := range params {
			if ref != nil && ref.Value != nil && ref.Value.In == openapi3.ParameterInHeader &&
				strings.EqualFold(ref.Value.Name, IdempotencyHeader) {
				return true
			}
		}
		return false
	}
	for path, item := range spec.Paths.Map() {
		if item == nil {
			continue
		}
		itemHas := hasHeader(item.Parameters)
		for method, op := range item.Operations() {
			if op != nil && (itemHas || hasHeader(op.Parameters)) {
				routes[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	return routes
}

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
			if rawKey == "" {
				next.ServeHTTP(w, r)
				return
			}
			routeKey := RoutePattern(r.Context())
			if routeKey == "" {
				routeKey = r.Method + " " + r.URL.Path
			}
			if !routes[routeKey] {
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
			reqHash := idempotency.HashRequest(r.Method, r.URL.RequestURI(), body)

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

			// Finalize using a detached context so client disconnects or timeouts
			// right after the handler commits do not leave the key stuck in_progress,
			// and release immediately if the handler panics.
			finished := false
			defer func(baseCtx context.Context) {
				if finished {
					return
				}
				relCtx, cancel := context.WithTimeout(context.WithoutCancel(baseCtx), idempotencyFinalizeTimeout)
				defer cancel()
				if err := store.Release(relCtx, principal.UserID, key); err != nil && resp != nil && resp.log != nil {
					resp.log.WarnContext(relCtx, "release idempotency key after panic", "error", err)
				}
			}(r.Context())

			capW := &captureWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(capW, r)

			finCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), idempotencyFinalizeTimeout)
			defer cancel()

			if !capW.wroteHdr || capW.status >= http.StatusInternalServerError || capW.overflowed {
				if err := store.Release(finCtx, principal.UserID, key); err != nil && resp != nil && resp.log != nil {
					resp.log.WarnContext(finCtx, "release idempotency key", "error", err)
				}
				finished = true
				return
			}
			hdrs := map[string]string{}
			for _, h := range replayHeaders() {
				if v := w.Header().Get(h); v != "" {
					hdrs[h] = v
				}
			}
			if err := store.Complete(finCtx, principal.UserID, key, idempotency.Record{
				Status:  capW.status,
				Headers: hdrs,
				Body:    capW.buf.Bytes(),
			}, clk.Now()); err != nil && resp != nil && resp.log != nil {
				resp.log.WarnContext(finCtx, "complete idempotency key", "error", err)
			}
			finished = true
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

func (c *captureWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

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
