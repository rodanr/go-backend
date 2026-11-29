// Package events is the public, versioned event contract of the notes feature.
//
// Other features may import this package (and nothing else of notes) to react
// to notes events. It depends only on the standard library and platform/ids,
// so it can be imported anywhere without creating cycles. A breaking change to
// a payload publishes a new version (NoteCreatedV2) next to the old one.
package events

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is implemented by every payload in this package. The service returns
// events from its use cases; the repository publishes them in the transaction
// that saves the change.
type Event interface{ isEvent() }

// Event type names, stable.
const (
	TypeNoteCreated  = "notes.note_created"
	TypeNoteArchived = "notes.note_archived"
)

// NoteCreatedV1 is published when a note is created. It carries ids only: the
// content of a note is user data and does not belong in event payloads or job rows.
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

func (NoteCreatedV1) isEvent()  {}
func (NoteArchivedV1) isEvent() {}
