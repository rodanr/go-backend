package notes

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is a domain event recorded by the aggregate. Domain events are plain
// facts in domain language; the Store maps them to the public, versioned
// contract in internal/notes/events before publishing.
type Event interface{ isEvent() }

// NoteCreated records that a note was created.
type NoteCreated struct {
	NoteID  ids.ID
	OwnerID ids.ID
	Title   string
	At      time.Time
}

// NoteArchived records that a note was archived.
type NoteArchived struct {
	NoteID  ids.ID
	OwnerID ids.ID
	At      time.Time
}

func (NoteCreated) isEvent()  {}
func (NoteArchived) isEvent() {}
