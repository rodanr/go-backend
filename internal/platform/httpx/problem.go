package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"example.com/go-backend/internal/platform/errs"
)

// ProblemContentType is the media type of RFC 9457 problem details.
const ProblemContentType = "application/problem+json"

// Problem is an RFC 9457 problem details object with the extensions this API
// documents: a stable machine-readable code, a request id and field problems.
type Problem struct {
	Type      string            `json:"type"`
	Title     string            `json:"title"`
	Status    int               `json:"status"`
	Detail    string            `json:"detail,omitempty"`
	Code      string            `json:"code"`
	RequestID string            `json:"request_id,omitempty"`
	Errors    []errs.FieldError `json:"errors,omitempty"`
}

// Responder turns errors into problem responses. It is the only place where
// error kinds become HTTP status codes.
type Responder struct {
	log *slog.Logger
}

// NewResponder returns a Responder that logs through log.
func NewResponder(log *slog.Logger) *Responder { return &Responder{log: log} }

// StatusFor maps an error kind to an HTTP status code.
func StatusFor(k errs.Kind) int {
	switch k {
	case errs.KindInvalid:
		return http.StatusUnprocessableEntity
	case errs.KindUnauthenticated:
		return http.StatusUnauthorized
	case errs.KindForbidden:
		return http.StatusForbidden
	case errs.KindNotFound:
		return http.StatusNotFound
	case errs.KindConflict:
		return http.StatusConflict
	case errs.KindPrecondition:
		return http.StatusPreconditionFailed
	case errs.KindPreconditionRequired:
		return http.StatusPreconditionRequired
	case errs.KindRateLimited:
		return http.StatusTooManyRequests
	case errs.KindUnavailable:
		return http.StatusServiceUnavailable
	case errs.KindTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

// Error writes err as a problem response. Unexpected errors are logged with
// their cause and answered with a generic body so internals never leak.
func (r *Responder) Error(w http.ResponseWriter, req *http.Request, err error) {
	e, ok := errs.As(err)
	switch {
	case ok:
	case errors.Is(err, context.DeadlineExceeded):
		// The request deadline (httpx.Timeout) expired somewhere below, wrapped
		// by whichever layer noticed it first.
		e = errs.Wrap(errs.ErrTimeout, err)
	default:
		e = errs.Wrap(errs.ErrInternal, err)
	}

	status := StatusFor(e.Kind)
	switch {
	case errors.Is(err, context.Canceled) && req.Context().Err() != nil:
		// The client went away; nobody reads this response, and it is not our fault.
		r.log.DebugContext(req.Context(), "request cancelled by the client")
	case e.Kind == errs.KindUnavailable:
		// Expected under load or while a dependency is down; not a bug to page on.
		r.log.WarnContext(req.Context(), "request refused: service unavailable", "error", err, "code", e.Code)
	case status >= http.StatusInternalServerError:
		r.log.ErrorContext(req.Context(), "request failed", "error", err, "code", e.Code)
	default:
		r.log.DebugContext(req.Context(), "request rejected", "error", err, "code", e.Code)
	}

	r.write(w, req, Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: e.Message,
		Code:   e.Code,
		Errors: e.Fields,
	})
}

// Status writes a problem for a transport-level condition (bad JSON, body too
// large, unknown route) that has no domain error behind it.
func (r *Responder) Status(w http.ResponseWriter, req *http.Request, status int, code, detail string, fields ...errs.FieldError) {
	r.write(w, req, Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
		Code:   code,
		Errors: fields,
	})
}

// NotFound is the fallback for routes that match nothing, so unknown paths get
// the same problem+json shape as every other error.
func (r *Responder) NotFound(w http.ResponseWriter, req *http.Request) {
	r.Status(w, req, http.StatusNotFound, errs.CodeNotFound, "no such route")
}

func (r *Responder) write(w http.ResponseWriter, req *http.Request, p Problem) {
	p.RequestID = RequestID(req.Context())
	if p.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	if p.Status == http.StatusServiceUnavailable && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "1") // transient by definition: try again shortly
	}
	w.Header().Set("Content-Type", ProblemContentType)
	w.WriteHeader(p.Status)
	if err := json.NewEncoder(w).Encode(p); err != nil {
		r.log.WarnContext(req.Context(), "write problem response", "error", err)
	}
}
