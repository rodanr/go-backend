// Package domain holds the notes business rules: the Note entity and its
// invariants, the domain errors and codes, and the Repository interface the
// service and the repository agree on. It does no I/O and imports only the
// standard library, platform/errs, platform/ids and notes/events.
package domain

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// Limits enforced by the entity (and mirrored by CHECK constraints).
const (
	MaxTitleLength = 200
	MaxBodyLength  = 10000
)

// Note is the entity: a personal note and the business rules about it.
//
// This file is the "entity" layer: it decides what is allowed (who may edit,
// what a valid title is) and never does I/O. Fields are exported so the
// repository can load and save it; outside this file and postgres/mapping.go,
// never assign them directly: call New, Edit or Archive so the rules apply.
type Note struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// NewNote validates input and returns a new Note owned by owner. The id is supplied
// by the caller (ids.New()) so tests are deterministic.
func NewNote(id, owner ids.ID, title, body string, now time.Time) (*Note, error) {
	title, err := validate(title, body)
	if err != nil {
		return nil, err
	}
	return &Note{
		ID: id, OwnerID: owner, Title: title, Body: body,
		CreatedAt: now, UpdatedAt: now, Version: 1,
	}, nil
}

// Archived reports whether the note has been archived.
func (n *Note) Archived() bool { return n.ArchivedAt != nil }

// Edit replaces the title and body. Only the owner may edit; to everyone else
// the note does not exist. ifVersion must equal the current version (optimistic
// concurrency from If-Match): an edit is always made against a version the
// caller has seen, never blindly over someone else's change. Archived notes are
// read-only.
func (n *Note) Edit(actor ids.ID, title, body string, now time.Time, ifVersion int) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if ifVersion != n.Version {
		return errs.ErrVersionMismatch
	}
	if n.Archived() {
		return ErrArchived
	}
	title, err := validate(title, body)
	if err != nil {
		return err
	}
	n.Title, n.Body, n.UpdatedAt = title, body, now
	return nil
}

// Archive archives the note. Only the owner may; archiving twice is a conflict.
func (n *Note) Archive(actor ids.ID, now time.Time) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if n.Archived() {
		return ErrAlreadyArchived
	}
	n.ArchivedAt, n.UpdatedAt = &now, now
	return nil
}

// requireOwner hides other people's notes: not the owner means not found, so
// the API never confirms that someone else's note exists.
func (n *Note) requireOwner(actor ids.ID) error {
	if n.OwnerID != actor {
		return errs.ErrNotFound
	}
	return nil
}

func validate(title, body string) (string, error) {
	title = strings.TrimSpace(title)
	if !utf8.ValidString(title) {
		title = "" // reported as required below: invalid text is not a title
	}
	var fields []errs.FieldError
	switch {
	case title == "":
		fields = append(fields, errs.FieldError{Field: "title", Code: "required", Message: "title must not be empty"})
	case utf8.RuneCountInString(title) > MaxTitleLength:
		fields = append(fields, errs.FieldError{Field: "title", Code: "too_long", Message: "title is too long"})
	case strings.ContainsFunc(title, unicode.IsControl):
		fields = append(fields, errs.FieldError{Field: "title", Code: "invalid_characters", Message: "title must not contain control characters"})
	}
	switch {
	case utf8.RuneCountInString(body) > MaxBodyLength:
		fields = append(fields, errs.FieldError{Field: "body", Code: "too_long", Message: "body is too long"})
	case !utf8.ValidString(body) || strings.ContainsFunc(body, isForbiddenInBody):
		// NUL in particular cannot be stored by Postgres: it would be a 500.
		fields = append(fields, errs.FieldError{Field: "body", Code: "invalid_characters", Message: "body must be valid text without control characters other than line breaks and tabs"})
	}
	if len(fields) > 0 {
		return "", errs.WithFields(ErrInvalid, fields...)
	}
	return title, nil
}

// isForbiddenInBody reports control characters other than tab and line breaks.
func isForbiddenInBody(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
}
