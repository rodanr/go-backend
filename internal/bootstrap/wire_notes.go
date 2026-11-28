package bootstrap

import (
	"example.com/go-backend/internal/notes"
	noteshttp "example.com/go-backend/internal/notes/httpapi"
	notespg "example.com/go-backend/internal/notes/postgres"
)

// wireNotes builds the notes feature: repository -> service -> handler.
func wireNotes(d deps) *noteshttp.Handler {
	svc := notes.NewService(notespg.New(d.pool, d.publisher), d.clock)
	return noteshttp.New(svc)
}
