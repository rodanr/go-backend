// Package app is the application facade of the notes feature, grouping every
// inbound write command and read query handler into one Application struct.
package app

import (
	"example.com/go-backend/internal/features/notes/app/command"
	"example.com/go-backend/internal/features/notes/app/query"
)

// Application exposes all inbound write and read capabilities of the notes feature.
type Application struct {
	Commands Commands
	Queries  Queries
}

// Commands holds the write command handlers of the notes feature.
type Commands struct {
	Create     command.CreateNoteHandler
	Update     command.UpdateNoteHandler
	Archive    command.ArchiveNoteHandler
	EraseOwner command.EraseOwnerNotesHandler
}

// Queries holds the read query handlers of the notes feature.
type Queries struct {
	Get  query.GetNoteHandler
	List query.ListNotesHandler
}
