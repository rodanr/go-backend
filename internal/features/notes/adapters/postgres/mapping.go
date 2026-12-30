package postgres

import (
	"example.com/go-backend/internal/features/notes/app/query"
	"example.com/go-backend/internal/features/notes/domain"
	notesdb "example.com/go-backend/internal/gen/db/notes"
)

func noteFromRow(r notesdb.Note) *domain.Note {
	return domain.RehydrateNote(domain.NoteSnapshot{
		ID:         r.ID,
		OwnerID:    r.OwnerID,
		Title:      r.Title,
		Body:       r.Body,
		ArchivedAt: r.ArchivedAt,
		CreatedAt:  r.CreatedAt,
		UpdatedAt:  r.UpdatedAt,
		Version:    int(r.Version),
	})
}

func viewFromRow(r notesdb.Note) query.NoteView {
	return query.NoteView{
		ID:         r.ID,
		OwnerID:    r.OwnerID,
		Title:      r.Title,
		Body:       r.Body,
		Archived:   r.ArchivedAt != nil,
		ArchivedAt: r.ArchivedAt,
		CreatedAt:  r.CreatedAt,
		UpdatedAt:  r.UpdatedAt,
		Version:    int(r.Version),
	}
}

func createParams(n *domain.Note) notesdb.CreateNoteParams {
	return notesdb.CreateNoteParams{
		ID:         n.ID(),
		OwnerID:    n.OwnerID(),
		Title:      n.Title(),
		Body:       n.Body(),
		ArchivedAt: n.ArchivedAt(),
		CreatedAt:  n.CreatedAt(),
		UpdatedAt:  n.UpdatedAt(),
		Version:    int64(n.Version()),
	}
}

func updateParams(n *domain.Note) notesdb.UpdateNoteParams {
	return notesdb.UpdateNoteParams{
		ID:         n.ID(),
		Title:      n.Title(),
		Body:       n.Body(),
		ArchivedAt: n.ArchivedAt(),
		UpdatedAt:  n.UpdatedAt(),
		Version:    int64(n.Version()),
	}
}
