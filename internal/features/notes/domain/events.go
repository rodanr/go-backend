package domain

import (
	"time"

	"example.com/go-backend/internal/platform/ids"
)

// Event is an internal domain event recorded by the Note aggregate when its
// state changes. Command handlers pull and translate these to public integration
// events inside the writing transaction.
type Event interface{ isDomainEvent() }

// NoteCreated is recorded when a new Note is created.
type NoteCreated struct {
	NoteID  ids.ID
	OwnerID ids.ID
	At      time.Time
}

// NoteArchived is recorded when a Note is archived.
type NoteArchived struct {
	NoteID  ids.ID
	OwnerID ids.ID
	At      time.Time
}

func (NoteCreated) isDomainEvent()  {}
func (NoteArchived) isDomainEvent() {}
