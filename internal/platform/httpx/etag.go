package httpx

import (
	"strconv"
	"strings"

	"example.com/go-backend/internal/platform/errs"
)

// ETag formats a resource version as a strong entity tag.
func ETag(version int) string { return `"` + strconv.Itoa(version) + `"` }

// ParseIfMatch reads an If-Match header holding a version produced by ETag.
// A nil or empty header means "no precondition" (callers that require one answer
// 428). A header that is not one of our
// tags (weak tags and "*" included) is a client error, not a silent "no precondition", so a client cannot
// believe it is protected from lost updates when it is not.
func ParseIfMatch(header *string) (*int, error) {
	if header == nil || strings.TrimSpace(*header) == "" {
		return nil, nil //nolint:nilnil // nil means "no precondition", which is a valid answer
	}
	// If-Match compares strongly (RFC 9110 §13.1.1): a weak tag never matches, and
	// the wildcard is not supported because every write here needs a version.
	raw := strings.TrimSpace(*header)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || strconv.Itoa(v) != raw {
		return nil, errs.Invalid(errs.CodeInvalidRequest, "If-Match must be an ETag returned by this API",
			errs.FieldError{Field: "If-Match", Code: "invalid", Message: "not a valid ETag"})
	}
	return &v, nil
}
