package postgres

import (
	notesdb "example.com/go-backend/internal/gen/db/notes"
	"example.com/go-backend/internal/notes"
)

// This file is the only place rows and domain snapshots meet. Keep it
// mechanical: no rules, no I/O.

func stateFromRow(r notesdb.Note) notes.State {
	return notes.State{
		ID: r.ID, OwnerID: r.OwnerID, Title: r.Title, Body: r.Body,
		ArchivedAt: r.ArchivedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Version: int(r.Version),
	}
}

func createParams(s notes.State) notesdb.CreateNoteParams {
	return notesdb.CreateNoteParams{
		ID: s.ID, OwnerID: s.OwnerID, Title: s.Title, Body: s.Body,
		ArchivedAt: s.ArchivedAt, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		Version: int64(s.Version),
	}
}

func updateParams(s notes.State) notesdb.UpdateNoteParams {
	return notesdb.UpdateNoteParams{
		ID: s.ID, Title: s.Title, Body: s.Body, ArchivedAt: s.ArchivedAt, UpdatedAt: s.UpdatedAt,
	}
}
