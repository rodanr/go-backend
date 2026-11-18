package bootstrap

import (
	noteshandler "example.com/go-backend/internal/notes/handler"
	notesrepo "example.com/go-backend/internal/notes/repository"
	notessvc "example.com/go-backend/internal/notes/service"
)

// wireNotes builds the notes feature: repository -> service -> handler.
func wireNotes(d deps) *noteshandler.Handler {
	svc := notessvc.New(notesrepo.New(d.pool, d.publisher), d.clock)
	return noteshandler.New(svc)
}
