# Follow one request: `PUT /v1/notes/{id}`

This walks one real request through the code, so you can see which file is which layer. Every other endpoint works the same way.

| Step | What happens | File |
| --- | --- | --- |
| 1 | The contract says what is accepted and returned. | `api/paths/notes.yaml`, `api/schemas/note.yaml` |
| 2 | Middleware: request id, access log, recovery, rate limit, bearer-token authentication, request validation against the spec. | `internal/platform/httpx`, `internal/bootstrap/app.go` |
| 3 | The generated strict server decodes the JSON and calls the handler. | `internal/gen/api` (generated, never edit) |
| 4 | The **handler** (`httpapi`) reads the caller from the context, parses `If-Match` (a missing one is refused with 428), turns the request into `notes.UpdateInput` and calls the service. Mapping only. | `internal/notes/httpapi/notes.go` (`UpdateNote`) |
| 5 | The **use case** reads the clock, then asks the repository to `Update` the note with a small pure function. | `internal/notes/service/update.go` |
| 6 | The **entity** decides: only the owner may edit (a stranger gets "not found"), the version must match, archived notes are read-only, the title must be valid. | `internal/notes/domain/note.go` (`Edit`) |
| 7 | The **repository** (`postgres`) opens a transaction, locks the row (`FOR NO KEY UPDATE`), loads the entity, runs the function from step 5, saves, publishes the events it returned and commits. | `internal/notes/postgres/repository.go` (`Update`), `notes.sql` |
| 8 | The events were written to the River outbox in the same transaction; a worker delivers them to subscribers later (idempotent). | `internal/platform/events` |
| 9 | The handler maps the saved entity to the response with an `ETag`. If anything failed, the error is returned and `httpx` maps it to a problem response in one place. | `internal/notes/httpapi/notes.go`, `internal/platform/httpx` |

Rules of thumb while reading: the handler never holds a business rule, a use case never holds SQL, the repository never holds a business rule, and the entity never does I/O.

To add your own endpoint, follow the same path backwards: change the spec, run `make gen`, add the use-case file in `internal/<m>/service`, add an entity method if there is a new rule, add SQL in `postgres/` only if the data access changes, then the mapping in `httpapi/`.
