# notes

Personal notes owned by one user.

## Files here

The folder holds only sub-packages, one per job:

| Folder | What lives there |
| --- | --- |
| `domain/` | The rules. The entity `Note` and its methods (`note.go`), error codes (`errors.go`) and the `Repository` interface with its data types (`repository.go`). Pure Go: no database, no HTTP, no clock. |
| `service/` | The use cases, one file each (`create.go`, `get.go`, `list.go`, `update.go`, `archive.go`), plus `service.go` (`Service`, `NewService`). They orchestrate; the entity decides. |
| `postgres/` | `domain.Repository` over Postgres: SQL (`notes.sql`), locking, row mapping. The only importer of `internal/gen/db/notes`. |
| `httpapi/` | HTTP handlers: JSON <-> use case inputs, nothing else. `handler.go` is the `Handler` type; the operations are in `notes.go`. The only importer of `internal/gen/api`. |
| `events/` | The public event contract other features may import. |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a business rule | `domain/note.go` (a method on the entity) |
| add a use case (a sequence of steps) | `service/`, its own file |
| change SQL, saving or locking | `postgres/` and `postgres/notes.sql` |
| map JSON/HTTP to a use case | `httpapi/` |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows httpapi -> service -> domain rules -> `domain.Repository` (postgres) -> database.

## Language

Use these words the same way in the code, the API and the docs.

| Term | Meaning |
| --- | --- |
| note | One piece of text with a title and a body, owned by exactly one user. |
| owner | The user who created the note. To everyone else the note does not exist (not found, never forbidden). |
| archived | A note that is read-only and hidden from the default list. Archiving twice is a conflict. |

## Talks to

- **Calls:** nothing in other features (it only needs the owner's id from the caller).
- **Publishes:** `notes.note_created` and `notes.note_archived` (see `events/`).
- **Listens to:** `identity.account_deleted` (see `worker/`): a deleted user's notes are deleted too, in batches, idempotently.
