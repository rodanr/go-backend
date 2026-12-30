# notes

Personal notes owned by one user.

## Feature shape (Hexagonal + CQRS)

| Folder | What lives there |
| --- | --- |
| `domain/` | Pure business rules: encapsulated `Note` aggregate (`note.go`), domain events (`events.go`), and error codes (`errors.go`). Zero I/O, no database, no HTTP, no clock. |
| `app/` | Application facade (`app.go`) grouping `Commands` and `Queries` into `Application`. |
| `app/command/` | Write use cases (`create.go`, `update.go`, `archive.go`, `erase.go`) colocating each command struct, handler contract, narrow consumer-side persistence interface, and handler implementation. Orchestrates `domain/`, `tx.Manager`, and `events.Publisher`. |
| `app/query/` | Read use cases (`get.go`, `list.go`) colocating each query struct, read DTO (`NoteView`), narrow read-model interface, and handler implementation. |
| `ports/httpapi/` | Inbound HTTP port (external → us) implementing the OpenAPI strict server over `app.Application`. Never imports `adapters/postgres/` or `domain/`. |
| `ports/worker/` | Inbound async port (external → us) subscribing to cross-feature events and calling `app.Commands`. |
| `adapters/postgres/` | Outbound persistence adapter (us → external) implementing write persistence (via `domain/`) and read projections (`app/query.NoteView`) over Postgres + sqlc. Never imports `app/` or `app/command/`. |
| `events/` | Public, versioned integration event contract other features may import. |

## Language

Use these words the same way in code, API, and docs.

| Term | Meaning |
| --- | --- |
| note | One piece of text with a title and a body, owned by exactly one user. |
| owner | The user who created the note. To everyone else the note does not exist (not found, never forbidden). |
| archived | A note that is read-only and hidden from the default list. Archiving twice is a conflict. |

## Talks to

- **Calls:** nothing in other features (it only needs the owner's id from the caller).
- **Publishes:** `notes.note_created` and `notes.note_archived` (see `events/`).
- **Listens to:** `identity.account_deleted` (see `ports/worker/`): a deleted user's notes are deleted in batches, idempotently.
