package httpx

import (
	"strconv"
	"strings"

	"example.com/go-backend/internal/platform/errs"
)

// ETag formats a resource version as a strong entity tag.
func ETag(version int) string { return `"` + strconv.Itoa(version) + `"` }

// ParseIfMatch reads an If-Match header holding a version produced by ETag.
// A nil or empty header means "no precondition". A header that is not one of our
// tags is a client error, not a silent "no precondition", so a client cannot
// believe it is protected from lost updates when it is not.
func ParseIfMatch(header *string) (*int, error) {
	if header == nil || strings.TrimSpace(*header) == "" {
		return nil, nil //nolint:nilnil // nil means "no precondition", which is a valid answer
	}
	raw := strings.TrimPrefix(strings.TrimSpace(*header), "W/")
	raw = strings.Trim(raw, `"`)
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return nil, errs.Invalid(errs.CodeInvalidRequest, "If-Match must be an ETag returned by this API",
			errs.FieldError{Field: "If-Match", Code: "invalid", Message: "not a valid ETag"})
	}
	return &v, nil
}
