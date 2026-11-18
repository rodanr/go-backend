package repository

import (
	notesdb "example.com/go-backend/internal/gen/db/notes"
	"example.com/go-backend/internal/notes/domain"
)

// This file is the only place rows and the entity meet. Keep it mechanical: no
// rules, no I/O. Rows are trusted (they were valid when written), so loading
// does not validate: rules may tighten without breaking old data.

func noteFromRow(r notesdb.Note) *domain.Note {
	return &domain.Note{
		ID: r.ID, OwnerID: r.OwnerID, Title: r.Title, Body: r.Body,
		ArchivedAt: r.ArchivedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Version: int(r.Version),
	}
}

func createParams(n *domain.Note) notesdb.CreateNoteParams {
	return notesdb.CreateNoteParams{
		ID: n.ID, OwnerID: n.OwnerID, Title: n.Title, Body: n.Body,
		ArchivedAt: n.ArchivedAt, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
		Version: int64(n.Version),
	}
}

func updateParams(n *domain.Note) notesdb.UpdateNoteParams {
	return notesdb.UpdateNoteParams{
		ID: n.ID, Title: n.Title, Body: n.Body, ArchivedAt: n.ArchivedAt, UpdatedAt: n.UpdatedAt,
	}
}
