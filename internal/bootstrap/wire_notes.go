package bootstrap

import (
	noteshttp "example.com/go-backend/internal/notes/httpapi"
	notespg "example.com/go-backend/internal/notes/postgres"
	notessvc "example.com/go-backend/internal/notes/service"
	notesworker "example.com/go-backend/internal/notes/worker"
)

// wireNotes builds the notes feature: repository -> service -> handler, and
// registers its event subscribers.
func wireNotes(d deps) *noteshttp.Handler {
	svc := notessvc.NewService(notespg.New(d.pool, d.publisher), d.clock)
	notesworker.Register(d.evReg, svc)
	return noteshttp.New(svc)
}
