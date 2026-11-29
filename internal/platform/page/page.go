// Package page implements keyset (cursor) pagination.
//
// Lists are ordered by a time-ordered primary key (UUIDv7), so the id of the
// last item is a stable cursor: no offsets, no skipped or repeated rows when
// data changes between requests. Cursors are opaque to clients.
package page

import (
	"encoding/base64"
	"strings"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

const cursorPrefix = "v1:"

// CodeInvalidCursor is returned for a malformed cursor.
const CodeInvalidCursor = "request.invalid_cursor"

// Encode returns the opaque cursor that resumes after id.
func Encode(id ids.ID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(cursorPrefix + id.String()))
}

// Decode parses a cursor produced by Encode.
func Decode(cursor string) (ids.ID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || !strings.HasPrefix(string(raw), cursorPrefix) {
		return ids.Nil(), errs.Invalid(CodeInvalidCursor, "cursor is not valid",
			errs.FieldError{Field: "cursor", Code: "invalid", Message: "cursor is not valid"})
	}
	payload := strings.TrimPrefix(string(raw), cursorPrefix)
	id, err := ids.Parse(payload)
	// Only the spelling Encode produces: the base64 decoder skips newlines and
	// Parse takes upper case, braces and urn: forms, which would give one position
	// many valid cursors.
	if err != nil || id.String() != payload || Encode(id) != cursor {
		return ids.Nil(), errs.Invalid(CodeInvalidCursor, "cursor is not valid",
			errs.FieldError{Field: "cursor", Code: "invalid", Message: "cursor is not valid"})
	}
	return id, nil
}

// Limit returns the requested page size clamped to [1, max], or def when unset.
func Limit(requested *int, def, maxLimit int) int {
	if requested == nil {
		return def
	}
	return min(max(*requested, 1), maxLimit)
}

// Trim splits a result fetched with limit+1 rows into the page and whether
// more rows exist. Fetching one extra row avoids a COUNT query.
func Trim[T any](rows []T, limit int) (items []T, more bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}
