package errs

// Stable error codes. Clients may switch on these, so a code is never renamed
// or reused: add a new one and deprecate the old. Document every code in
// docs/api.md. Features add their own codes in their domain package using
// this naming scheme: "<feature>.<reason>".
const (
	CodeInternal             = "internal"
	CodeInvalidRequest       = "request.invalid"
	CodeUnauthenticated      = "auth.unauthenticated"
	CodeForbidden            = "auth.forbidden"
	CodeNotFound             = "resource.not_found"
	CodeConflict             = "resource.conflict"
	CodeVersionMismatch      = "resource.version_mismatch"
	CodePreconditionRequired = "resource.precondition_required"
	CodeRateLimited          = "request.rate_limited"
	CodeUnavailable          = "service.unavailable"
	CodeTimeout              = "request.timeout"
	CodeBodyTooLarge         = "request.body_too_large"
	CodeMethodNotAllowed     = "request.method_not_allowed"
)

// Common sentinels. Return Wrap(ErrX, cause) when a cause should be kept.
var (
	ErrInternal             = New(KindInternal, CodeInternal, "internal error")
	ErrUnauthenticated      = New(KindUnauthenticated, CodeUnauthenticated, "authentication required")
	ErrForbidden            = New(KindForbidden, CodeForbidden, "not allowed")
	ErrNotFound             = New(KindNotFound, CodeNotFound, "resource not found")
	ErrConflict             = New(KindConflict, CodeConflict, "resource conflicts with current state")
	ErrVersionMismatch      = New(KindPrecondition, CodeVersionMismatch, "resource was modified by someone else")
	ErrPreconditionRequired = New(KindPreconditionRequired, CodePreconditionRequired, "this operation needs an If-Match header with the ETag of the version you are changing")
	ErrRateLimited          = New(KindRateLimited, CodeRateLimited, "too many requests")
	ErrUnavailable          = New(KindUnavailable, CodeUnavailable, "service temporarily unavailable")
	ErrTimeout              = New(KindTimeout, CodeTimeout, "the request took too long")
)
