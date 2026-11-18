// Package events is the public, versioned event contract of the notes module.
//
// Other modules may import this package (and nothing else of notes) to react
// to notes events. It depends only on the standard library and platform/ids,
// so it can be imported anywhere without creating cycles. A breaking change to
// a payload publishes a new version (NoteCreatedV2) next to the old one.
package events

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event type names, stable.
const (
	TypeNoteCreated  = "notes.note_created"
	TypeNoteArchived = "notes.note_archived"
)

// NoteCreatedV1 is published when a note is created.
type NoteCreatedV1 struct {
	NoteID  ids.ID    `json:"note_id"`
	OwnerID ids.ID    `json:"owner_id"`
	Title   string    `json:"title"`
	At      time.Time `json:"at"`
}

// NoteArchivedV1 is published when a note is archived.
type NoteArchivedV1 struct {
	NoteID  ids.ID    `json:"note_id"`
	OwnerID ids.ID    `json:"owner_id"`
	At      time.Time `json:"at"`
}
