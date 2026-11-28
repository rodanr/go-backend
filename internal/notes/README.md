# notes

Personal notes owned by one user.

## Files here

Everything at the top of this folder is business code: open it to see what the feature does.

| File | What it holds |
| --- | --- |
| `note.go` | The entity `Note` and its rules (`NewNote`, `Edit`, `Archive`). Pure Go: no database, no HTTP, no clock. |
| `errors.go` | Error codes (`notes.<reason>`). |
| `repository.go` | The `Repository` interface and its parameter types: what the use cases need from storage. |
| `service.go` and one file per use case | `Service`, `NewService`, and `create.go`, `get.go`, `list.go`, `update.go`, `archive.go`. They orchestrate; the entity decides. |
| `ports.go` | (when needed) small interfaces for third parties and for other features. |

Plumbing sits in sub-folders you rarely open:

| Folder | What lives there |
| --- | --- |
| `postgres/` | `Repository` over Postgres: SQL (`notes.sql`), locking, row mapping. The only importer of `internal/gen/db/notes`. |
| `httpapi/` | HTTP handlers: JSON <-> use case inputs, nothing else. The only importer of `internal/gen/api`. |
| `events/` | The public event contract other features may import. |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a business rule | `note.go` (a method on the entity) |
| add a use case (a sequence of steps) | its own file here |
| change SQL, saving or locking | `postgres/` and `postgres/notes.sql` |
| map JSON/HTTP to a use case | `httpapi/` |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows httpapi -> use case -> entity rules -> `Repository` (postgres) -> database.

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
- **Listens to:** nothing.
