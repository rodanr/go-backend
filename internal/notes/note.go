// Package notes is the reference module: personal notes owned by one user.
//
// It demonstrates every convention of the template: a pure domain with
// invariants and permission rules, an application layer of one use case per
// file, a Store over sqlc, and generated-API handlers that only map. Copy its
// shape (via tools/newmodule) for new modules.
//
// This package is the domain. It imports only the standard library and
// platform/errs and platform/ids, and never reads the clock or touches I/O.
package notes

import (
	"strings"
	"time"
	"unicode/utf8"

	"example.com/go-backend/internal/platform/errs"
	"example.com/go-backend/internal/platform/ids"
)

// Limits enforced by the domain (and mirrored by CHECK constraints).
const (
	MaxTitleLength = 200
	MaxBodyLength  = 10000
)

// Note is the aggregate. Fields are unexported: it changes only through
// methods that enforce its rules.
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

// State is the persistence snapshot of a Note: the single place where storage
// and domain meet. Rehydrate and State are the only conversions.
type State struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// Create validates input and returns a new Note owned by owner, recording a
// NoteCreated event. The id is supplied by the caller (ids.New()) so tests are
// deterministic.
func Create(id, owner ids.ID, title, body string, now time.Time) (*Note, error) {
	title, err := validate(title, body)
	if err != nil {
		return nil, err
	}
	n := &Note{
		id: id, ownerID: owner, title: title, body: body,
		createdAt: now, updatedAt: now, version: 1,
	}
	n.record(NoteCreated{NoteID: id, OwnerID: owner, Title: title, At: now})
	return n, nil
}

// Rehydrate rebuilds a Note from storage. It does not validate: stored data
// was valid when written, and rules may tighten without breaking old rows.
func Rehydrate(s State) *Note {
	return &Note{
		id: s.ID, ownerID: s.OwnerID, title: s.Title, body: s.Body,
		archivedAt: s.ArchivedAt, createdAt: s.CreatedAt, updatedAt: s.UpdatedAt, version: s.Version,
	}
}

// State returns the persistence snapshot.
func (n *Note) State() State {
	return State{
		ID: n.id, OwnerID: n.ownerID, Title: n.title, Body: n.body,
		ArchivedAt: n.archivedAt, CreatedAt: n.createdAt, UpdatedAt: n.updatedAt, Version: n.version,
	}
}

// Edit replaces the title and body. Only the owner may edit; to everyone else
// the note does not exist. ifVersion, when set, must equal the current version
// (optimistic concurrency from If-Match). Archived notes are read-only.
func (n *Note) Edit(actor ids.ID, title, body string, now time.Time, ifVersion *int) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if ifVersion != nil && *ifVersion != n.version {
		return errs.ErrVersionMismatch
	}
	if n.archivedAt != nil {
		return ErrArchived
	}
	title, err := validate(title, body)
	if err != nil {
		return err
	}
	n.title, n.body, n.updatedAt = title, body, now
	return nil
}

// Archive archives the note. Only the owner may; archiving twice is a conflict.
func (n *Note) Archive(actor ids.ID, now time.Time) error {
	if err := n.requireOwner(actor); err != nil {
		return err
	}
	if n.archivedAt != nil {
		return ErrAlreadyArchived
	}
	n.archivedAt, n.updatedAt = &now, now
	n.record(NoteArchived{NoteID: n.id, OwnerID: n.ownerID, At: now})
	return nil
}

// PullEvents returns the events recorded since the last call and clears them.
// The Store publishes them in the transaction that saves the aggregate.
func (n *Note) PullEvents() []Event {
	out := n.events
	n.events = nil
	return out
}

// View returns the read model of the note.
func (n *Note) View() View { return ViewOf(n.State()) }

func (n *Note) record(e Event) { n.events = append(n.events, e) }

// requireOwner hides other people's notes: not the owner means not found, so
// the API never confirms that someone else's note exists.
func (n *Note) requireOwner(actor ids.ID) error {
	if n.ownerID != actor {
		return errs.ErrNotFound
	}
	return nil
}

func validate(title, body string) (string, error) {
	title = strings.TrimSpace(title)
	var fields []errs.FieldError
	switch {
	case title == "":
		fields = append(fields, errs.FieldError{Field: "title", Code: "required", Message: "title must not be empty"})
	case utf8.RuneCountInString(title) > MaxTitleLength:
		fields = append(fields, errs.FieldError{Field: "title", Code: "too_long", Message: "title is too long"})
	}
	if utf8.RuneCountInString(body) > MaxBodyLength {
		fields = append(fields, errs.FieldError{Field: "body", Code: "too_long", Message: "body is too long"})
	}
	if len(fields) > 0 {
		return "", errs.WithFields(ErrInvalid, fields...)
	}
	return title, nil
}
