# notes

Personal notes owned by one user.

## Feature shape (Hexagonal + CQRS)

| Folder | What lives there |
| --- | --- |
| `domain/` | Pure business rules: encapsulated `Note` aggregate (`note.go`), domain events (`events.go`), and error codes (`errors.go`). Zero I/O, no database, no HTTP, no clock. |
| `ports/` | Explicit Hexagonal boundary (zero implementations): inbound command/query contracts and view DTOs (`inbound.go`), and narrow outbound persistence ports (`outbound.go`). |
| `app/command/` | Write use cases (`create.go`, `update.go`, `archive.go`, `erase.go`). Orchestrate `domain/`, `ports/`, `tx.Manager`, and `events.Publisher`. |
| `app/query/` | Read use cases (`get.go`, `list.go`). Read directly through `ports.NoteReader` into `ports.NoteView` DTOs. |
| `adapters/postgres/` | Outbound persistence adapter implementing `ports.NoteWriter`, `ports.NoteReader`, and `ports.OwnerNoteDeleter` over Postgres + sqlc. Never imports `app/`. |
| `adapters/httpapi/` | Inbound HTTP adapter implementing the OpenAPI strict server over `ports/` inbound handlers. Never imports `adapters/postgres/` or `domain/`. |
| `adapters/worker/` | Inbound async adapter subscribing to cross-feature events and calling `ports/` inbound commands. |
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
- **Listens to:** `identity.account_deleted` (see `adapters/worker/`): a deleted user's notes are deleted in batches, idempotently.
