# identity

Accounts and sessions: registration, sign-in, token refresh, email verification and password recovery.

A feature folder holds only sub-packages, one per layer:

| Folder | What lives there |
| --- | --- |
| `domain/` | The entity `User`, `Email` and the password policy with their rules (`user.go`, `email.go`, `password_policy.go`), domain errors and codes (`errors.go`) and the `Repository` interface with its data types (`repository.go`). Pure Go: no database, no HTTP. |
| `service/` | The use cases, one file each (`login.go`, `signup.go`, ...), plus `service.go` (`Service`, `Config`, `New`), `ports.go` (hasher and mailer) and `notify.go` (outgoing mail). Includes the use cases that background work runs (`cleanup.go`, `audit.go`). Orchestrates; decides nothing about business meaning. |
| `worker/` | Background entry points: the job workers and the event subscribers. They only call service use cases, like `handler` does for HTTP. |
| `repository/` | The `domain.Repository` over Postgres: SQL (`identity.sql`), locking, row mapping. The only importer of `internal/gen/db/identity`. |
| `handler/` | HTTP handlers: JSON <-> use case inputs, nothing else. The only importer of `internal/gen/api`. |
| `events/` | The public event contract other features may import. |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a rule about emails, passwords or lockout | `domain/` (`user.go`, `email.go`, `password_policy.go`) |
| add a use case (a sequence of steps) | `service/`, its own file |
| change SQL, saving or locking | `repository/` and `repository/identity.sql` |
| map JSON/HTTP to a use case | `handler/` |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows handler -> service -> domain rules -> repository -> database.
