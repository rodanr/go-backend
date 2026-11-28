package bootstrap

import (
	noteshttp "example.com/go-backend/internal/notes/httpapi"
	notespg "example.com/go-backend/internal/notes/postgres"
	notessvc "example.com/go-backend/internal/notes/service"
)

// wireNotes builds the notes feature: repository -> service -> handler.
func wireNotes(d deps) *noteshttp.Handler {
	svc := notessvc.NewService(notespg.New(d.pool, d.publisher), d.clock)
	return noteshttp.New(svc)
}
