// Package domain holds the notes business rules: the encapsulated Note
// aggregate, domain events, and error codes. It does no I/O and imports only
// the standard library, platform/errs, and platform/ids.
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

// Note is an encapsulated aggregate representing a personal note and its
// business invariants. State changes happen exclusively through methods.
type Note struct {
	id         ids.ID
	ownerID    ids.ID
	title      string
	body       string
	archivedAt *time.Time
	createdAt  time.Time
	updatedAt  time.Time
	version    int
	events     []Event
}

// NoteSnapshot is the mechanical persistence snapshot used to rehydrate a Note
// from storage without re-running creation validation.
type NoteSnapshot struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// NewNote validates input, creates a new Note owned by owner, and records NoteCreated.
func NewNote(id, owner ids.ID, title, body string, now time.Time) (*Note, error) {
	title, err := validate(title, body)
	if err != nil {
		return nil, err
	}
	n := &Note{
		id: id, ownerID: owner, title: title, body: body,
		createdAt: now, updatedAt: now, version: 1,
	}
	n.events = append(n.events, NoteCreated{NoteID: id, OwnerID: owner, At: now})
	return n, nil
}

// RehydrateNote rebuilds a Note from trusted storage rows without validation.
func RehydrateNote(s NoteSnapshot) *Note {
	var archivedAt *time.Time
	if s.ArchivedAt != nil {
		t := *s.ArchivedAt
		archivedAt = &t
	}
	return &Note{
		id: s.ID, ownerID: s.OwnerID, title: s.Title, body: s.Body,
		archivedAt: archivedAt, createdAt: s.CreatedAt, updatedAt: s.UpdatedAt,
		version: s.Version,
	}
}

// ID returns the note identifier.
func (n *Note) ID() ids.ID { return n.id }

// OwnerID returns the owner's identifier.
func (n *Note) OwnerID() ids.ID { return n.ownerID }

// Title returns the note title.
func (n *Note) Title() string { return n.title }

// Body returns the note body.
func (n *Note) Body() string { return n.body }

// Archived reports whether the note has been archived.
func (n *Note) Archived() bool { return n.archivedAt != nil }

// ArchivedAt returns a copy of the archive timestamp, or nil if active.
func (n *Note) ArchivedAt() *time.Time {
	if n.archivedAt == nil {
		return nil
	}
	t := *n.archivedAt
	return &t
}

// CreatedAt returns when the note was created.
func (n *Note) CreatedAt() time.Time { return n.createdAt }

// UpdatedAt returns when the note was last modified.
func (n *Note) UpdatedAt() time.Time { return n.updatedAt }

// Version returns the optimistic-concurrency version number.
func (n *Note) Version() int { return n.version }

// PullEvents returns and clears all domain events recorded since creation or
// the last pull.
func (n *Note) PullEvents() []Event {
	if len(n.events) == 0 {
		return nil
	}
	out := n.events
	n.events = nil
	return out
}

// Edit replaces the title and body. Only the owner may edit; ifVersion must
// match the current version; archived notes are read-only.
func (n *Note) Edit(actor ids.ID, title, body string, now time.Time, ifVersion int) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if ifVersion != n.version {
		return errs.ErrVersionMismatch
	}
	if n.Archived() {
		return ErrArchived
	}
	title, err := validate(title, body)
	if err != nil {
		return err
	}
	n.title, n.body, n.updatedAt = title, body, now
	return nil
}

// Archive archives the note and records NoteArchived. Only the owner may;
// archiving twice is a conflict.
func (n *Note) Archive(actor ids.ID, now time.Time) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if n.Archived() {
		return ErrAlreadyArchived
	}
	t := now
	n.archivedAt, n.updatedAt = &t, now
	n.events = append(n.events, NoteArchived{NoteID: n.id, OwnerID: n.ownerID, At: now})
	return nil
}

func (n *Note) requireOwner(actor ids.ID) error {
	if n.ownerID != actor {
		return errs.ErrNotFound
	}
	return nil
}

func validate(title, body string) (string, error) {
	title = strings.TrimSpace(title)
	if !utf8.ValidString(title) {
		title = ""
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
		fields = append(fields, errs.FieldError{Field: "body", Code: "invalid_characters", Message: "body must be valid text without control characters other than line breaks and tabs"})
	}
	if len(fields) > 0 {
		return "", errs.WithFields(ErrInvalid, fields...)
	}
	return title, nil
}

func isForbiddenInBody(r rune) bool {
	return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
}
