// Package ports defines the explicit Hexagonal boundary of the notes feature:
// inbound command/query contracts & view DTOs (inbound.go) and narrow outbound
// persistence interfaces (outbound.go). It contains zero implementations.
package ports

import (
	"time"

	"example.com/go-backend/internal/platform/cqrs"
	"example.com/go-backend/internal/platform/ids"
)

// NoteView is the read/response DTO crossing the notes boundary.
type NoteView struct {
	ID         ids.ID
	OwnerID    ids.ID
	Title      string
	Body       string
	Archived   bool
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Version    int
}

// NotePage is one keyset-paginated page of NoteViews.
type NotePage struct {
	Items      []NoteView
	NextCursor string
}

// CreateNoteCommand creates a new note owned by OwnerID.
type CreateNoteCommand struct {
	OwnerID ids.ID
	Title   string
	Body    string
}

// UpdateNoteCommand replaces a note's title and body under optimistic concurrency.
type UpdateNoteCommand struct {
	ActorID   ids.ID
	NoteID    ids.ID
	Title     string
	Body      string
	IfVersion int
}

// ArchiveNoteCommand archives a note.
type ArchiveNoteCommand struct {
	ActorID ids.ID
	NoteID  ids.ID
}

// EraseOwnerNotesCommand deletes all notes owned by OwnerID.
type EraseOwnerNotesCommand struct {
	OwnerID ids.ID
}

// GetNoteQuery fetches a single note owned by OwnerID.
type GetNoteQuery struct {
	OwnerID ids.ID
	NoteID  ids.ID
}

// ListNotesQuery pages through OwnerID's notes, newest first.
type ListNotesQuery struct {
	OwnerID         ids.ID
	Limit           *int
	Cursor          string
	IncludeArchived bool
}

// Commands groups the inbound write ports exposed to adapters (HTTP, workers).
type Commands struct {
	Create     cqrs.CommandResultHandler[CreateNoteCommand, NoteView]
	Update     cqrs.CommandResultHandler[UpdateNoteCommand, NoteView]
	Archive    cqrs.CommandHandler[ArchiveNoteCommand]
	EraseOwner cqrs.CommandHandler[EraseOwnerNotesCommand]
}

// Queries groups the inbound read ports exposed to adapters (HTTP).
type Queries struct {
	Get  cqrs.QueryHandler[GetNoteQuery, NoteView]
	List cqrs.QueryHandler[ListNotesQuery, NotePage]
}
