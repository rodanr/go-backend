// Package events is the public, versioned integration event contract of the
// notes feature. Other features may import this package (and nothing else of
// notes) to react to notes events.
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

// NoteCreatedV1 is published when a note is created. It carries IDs only.
type NoteCreatedV1 struct {
	NoteID  ids.ID    `json:"note_id"`
	OwnerID ids.ID    `json:"owner_id"`
	At      time.Time `json:"at"`
}

// NoteArchivedV1 is published when a note is archived.
type NoteArchivedV1 struct {
	NoteID  ids.ID    `json:"note_id"`
	OwnerID ids.ID    `json:"owner_id"`
	At      time.Time `json:"at"`
}
