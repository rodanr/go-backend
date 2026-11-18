# notes

Personal notes owned by one user.

A feature folder holds only sub-packages, one per layer:

| Folder | What lives there |
| --- | --- |
| `domain/` | The entity `Note` and its rules (`note.go`), domain errors and codes (`errors.go`) and the `Repository` interface with its data types (`repository.go`). Pure Go: no database, no HTTP. |
| `service/` | The use cases, one file each (`create.go`, `get.go`, ...), plus `service.go` (`Service`, `New`). Orchestrates; decides nothing about business meaning. |
| `repository/` | The `domain.Repository` over Postgres: SQL (`notes.sql`), locking, row mapping. The only importer of `internal/gen/db/notes`. |
| `handler/` | HTTP handlers: JSON <-> use case inputs, nothing else. The only importer of `internal/gen/api`. |
| `events/` | The public event contract other features may import. |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a business rule | `domain/note.go` (a method on the entity) |
| add a use case (a sequence of steps) | `service/`, its own file |
| change SQL, saving or locking | `repository/` and `repository/notes.sql` |
| map JSON/HTTP to a use case | `handler/` |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows handler -> service -> domain rules -> repository -> database.
