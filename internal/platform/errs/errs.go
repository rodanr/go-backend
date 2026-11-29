// Package errs defines the error model shared by every layer.
//
// Domain and application code return *Error values carrying a Kind, a stable
// machine-readable Code and an optional list of field problems. Only the HTTP
// layer (platform/httpx) translates them into status codes and RFC 9457 bodies,
// so business code never mentions HTTP.
package errs

import (
	"errors"
	"fmt"
)

// Kind classifies an error independently of any transport.
type Kind int

const (
	// KindInternal is an unexpected failure; the cause is hidden from clients.
	KindInternal Kind = iota
	// KindInvalid means the request is well formed but violates input rules.
	KindInvalid
	// KindUnauthenticated means credentials are missing or wrong.
	KindUnauthenticated
	// KindForbidden means the caller is known but not allowed.
	KindForbidden
	// KindNotFound means the resource does not exist (or is hidden from the caller).
	KindNotFound
	// KindConflict means the request clashes with current state.
	KindConflict
	// KindPrecondition means an If-Match style precondition no longer holds.
	KindPrecondition
	// KindPreconditionRequired means the request must carry an If-Match style
	// precondition and did not (HTTP 428).
	KindPreconditionRequired
	// KindRateLimited means the caller must slow down.
	KindRateLimited
	// KindUnavailable means a dependency is temporarily unavailable.
	KindUnavailable
	// KindTimeout means the request ran out of time before it could finish.
	KindTimeout
)

func (k Kind) String() string {
	switch k {
	case KindInvalid:
		return "invalid"
	case KindUnauthenticated:
		return "unauthenticated"
	case KindForbidden:
		return "forbidden"
	case KindNotFound:
		return "not_found"
	case KindConflict:
		return "conflict"
	case KindPrecondition:
		return "precondition_failed"
	case KindPreconditionRequired:
		return "precondition_required"
	case KindRateLimited:
		return "rate_limited"
	case KindUnavailable:
		return "unavailable"
	case KindTimeout:
		return "timeout"
	default:
		return "internal"
	}
}

// FieldError describes one invalid input field.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error is the single error type produced by domain and application code.
type Error struct {
	Kind    Kind
	Code    string // stable, documented in codes.go; clients may switch on it
	Message string // safe to show to clients
	Fields  []FieldError
	Err     error // underlying cause; never sent to clients
}

func (e *Error) Error() string {
	switch {
	case e.Err != nil:
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	default:
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
}

// Unwrap exposes the cause to errors.Is / errors.As.
func (e *Error) Unwrap() error { return e.Err }

// New builds an Error.
func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

// Wrap attaches a cause to a copy of e, leaving the shared sentinel untouched.
func Wrap(e *Error, cause error) *Error {
	c := *e
	c.Err = cause
	return &c
}

// WithFields returns a copy of e carrying field problems.
func WithFields(e *Error, fields ...FieldError) *Error {
	c := *e
	c.Fields = append([]FieldError(nil), fields...)
	return &c
}

// Invalid is shorthand for a KindInvalid error.
func Invalid(code, message string, fields ...FieldError) *Error {
	return &Error{Kind: KindInvalid, Code: code, Message: message, Fields: fields}
}

// KindOf returns the Kind of the first *Error in err's chain, or KindInternal.
func KindOf(err error) Kind {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Kind
	}
	return KindInternal
}

// As returns the first *Error in err's chain.
func As(err error) (*Error, bool) {
	return errors.AsType[*Error](err)
}

// Is reports whether err carries an *Error with the given code.
func Is(err error, code string) bool {
	e, ok := As(err)
	return ok && e.Code == code
}
