# Follow one request: `PUT /v1/notes/{id}`

This walks one real request through the code, so you can see which file is which layer. Every other endpoint works the same way.

| Step | What happens | File |
| --- | --- | --- |
| 1 | The contract says what is accepted and returned. | `api/paths/notes.yaml`, `api/schemas/note.yaml` |
| 2 | Middleware: request id, access log, recovery, rate limit, bearer-token authentication, request validation against the spec. | `internal/platform/httpx`, `internal/bootstrap/app.go` |
| 3 | The generated strict server decodes the JSON and calls the handler. | `internal/gen/api` (generated, never edit) |
| 4 | The **handler** (`adapters/httpapi`) reads the caller from the context, parses `If-Match` (a missing one is refused with 428), turns the request into `command.Update` and calls `h.app.Commands.Update`. Mapping only. | `internal/features/notes/adapters/httpapi/notes.go` (`UpdateNote`) |
| 5 | The **command handler** (`app/command`) reads the clock, starts a transaction (`tx.Manager.WithinTx`), locks the note via its consumer-side `UpdateRepository`, invokes `n.Edit`, saves, and publishes domain events. | `internal/features/notes/app/command/update.go` |
| 6 | The **entity** (`domain`) decides: only the owner may edit (a stranger gets "not found"), the version must match, archived notes are read-only, the title must be valid. | `internal/features/notes/domain/note.go` (`Edit`) |
| 7 | The **postgres adapter** (`adapters/postgres`) executes `FOR NO KEY UPDATE` and `UPDATE` in the active transaction from `ctx` via sqlc. | `internal/features/notes/adapters/postgres/repository.go`, `notes.sql` |
| 8 | The events were written to the transactional outbox in the same transaction; a worker delivers them to subscribers later (idempotent). | `internal/platform/events`, `internal/infra/river` |
| 9 | The handler maps `query.NoteView` to the response with an `ETag`. If anything failed, the error is returned and `httpx` maps it to a problem response in one place. | `internal/features/notes/adapters/httpapi/notes.go`, `internal/platform/httpx` |

Rules of thumb while reading: the handler never holds a business rule, a use case never holds SQL, the repository never holds a business rule, and the entity never does I/O.

To add your own endpoint, follow the same path backwards: change the spec, run `make gen`, add an aggregate method in `domain/` if there is a new rule, add the handler + command/query struct + consumer-side interface in `app/command/` or `app/query/` and expose it on `app/app.go`, add SQL in `adapters/postgres/` only if data access changes, then add the mapping in `adapters/httpapi/`.
