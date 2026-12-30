package bootstrap

import (
	noteshttp "example.com/go-backend/internal/features/notes/adapters/httpapi"
	notespg "example.com/go-backend/internal/features/notes/adapters/postgres"
	notesworker "example.com/go-backend/internal/features/notes/adapters/worker"
	notescmd "example.com/go-backend/internal/features/notes/app/command"
	notesqry "example.com/go-backend/internal/features/notes/app/query"
	notesports "example.com/go-backend/internal/features/notes/ports"
	"example.com/go-backend/internal/platform/cqrs"
)

// wireNotes builds the notes feature: outbound postgres adapter -> CQRS command
// and query handlers (decorated) -> inbound httpapi and worker adapters.
func wireNotes(d deps) *noteshttp.Handler {
	repo := notespg.New(d.pool)
	cmds := notesports.Commands{
		Create:     cqrs.DecorateCommandResult("notes.create", notescmd.NewCreateHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
		Update:     cqrs.DecorateCommandResult("notes.update", notescmd.NewUpdateHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
		Archive:    cqrs.DecorateCommand("notes.archive", notescmd.NewArchiveHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
		EraseOwner: cqrs.DecorateCommand("notes.erase_owner", notescmd.NewEraseOwnerHandler(repo), d.cqrs),
	}
	queries := notesports.Queries{
		Get:  cqrs.DecorateQuery("notes.get", notesqry.NewGetHandler(repo), d.cqrs),
		List: cqrs.DecorateQuery("notes.list", notesqry.NewListHandler(repo), d.cqrs),
	}
	notesworker.Register(d.evReg, cmds)
	return noteshttp.New(cmds, queries)
}
