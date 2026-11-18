package bootstrap

import (
	"example.com/go-backend/internal/notes"
	noteshandler "example.com/go-backend/internal/notes/handler"
	notesrepo "example.com/go-backend/internal/notes/repository"
)

// wireNotes builds the notes feature: repository -> service -> handler.
func wireNotes(d deps) *noteshandler.Handler {
	svc := notes.NewService(notesrepo.New(d.pool, d.publisher), d.clock)
	return noteshandler.New(svc)
}
