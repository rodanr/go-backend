# identity

Accounts and sessions: registration, sign-in, token refresh, email verification and password recovery.

## Files here

The folder holds only sub-packages, one per job:

| Folder | What lives there |
| --- | --- |
| `domain/` | The rules. The entity `User`, `Email` and the password policy (`user.go`, `email.go`, `password_policy.go`), error codes (`errors.go`), token prefixes (`token_prefixes.go`), the `Repository` interface (`repository.go`) and the data types its methods use (`repository_types.go`). Pure Go: no database, no HTTP, no clock. |
| `service/` | The use cases, one file each (`login.go`, `signup.go`, `refresh.go`, ...), plus `service.go` (`Service`, `Config`, `NewService`), `ports.go` (hasher and mailer) and `notify.go` (outgoing mail). Includes the use cases that background work runs (`cleanup.go`, `audit.go`). They orchestrate; the entities decide. |
| `postgres/` | `domain.Repository` over Postgres: SQL (`identity.sql`), locking, row mapping. The only importer of `internal/gen/db/identity`. |
| `httpapi/` | HTTP handlers: JSON <-> use case inputs, nothing else. `handler.go` is the `Handler` type; the operations are in `accounts.go`, `sessions.go` and `passwords.go`. The only importer of `internal/gen/api`. |
| `worker/` | Background entry points: the job workers and the event subscribers. They only call use cases, like `httpapi` does for HTTP. |
| `events/` | The public event contract other features may import. |

The use cases in `service/` by concern:

| Concern | Files |
| --- | --- |
| accounts | `signup.go`, `verify_email.go`, `get_me.go`, `account.go` (the read model), `admin.go` (operator commands) |
| sessions | `login.go`, `logout.go`, `refresh.go`, `authenticate.go`, `session.go` (the token pair) |
| passwords | `password_reset.go` (change, request reset, confirm reset) |
| background work | `cleanup.go`, `audit.go`, `notify.go` (outgoing mail) |
| wiring | `service.go` (`Service`, `Config`), `ports.go` (hasher and mailer) |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a rule about emails, passwords or lockout | `domain/` (`user.go`, `email.go`, `password_policy.go`) |
| add a use case (a sequence of steps) | `service/`, its own file |
| change SQL, saving or locking | `postgres/` and `postgres/identity.sql` |
| map JSON/HTTP to a use case | `httpapi/` |
| react to a job or an event | `worker/` (it calls a use case) |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows httpapi -> service -> domain rules -> `domain.Repository` (postgres) -> database.

## Language

| Term | Meaning |
| --- | --- |
| user | An account, identified by a verified-or-not email address. |
| session | One sign-in: an access token plus a single-use refresh token. Reusing a refresh token revokes the session. It ends at the latest 90 days after sign-in. The owner can list their sessions and end any one. |
| tombstone | What remains of a deleted account: the row and its id (so other features' rows and the audit log stay valid), with no email, no password and a `deleted_at`. |
| invite | A single-use code that lets an email address sign up when signup mode is `invite`. |

## Talks to

- **Calls:** the mail queue (through `Repository.QueueMail`, in the same transaction as the token the email carries) and the password hasher.
- **Publishes:** `identity.user_registered`, `identity.email_verified`, `identity.password_changed`, `identity.login_succeeded`, `identity.login_failed`, `identity.account_deleted` (see `events/`). Features that hold data about a user subscribe to the last one and erase it.
- **Listens to:** its own events, to write the audit log (`worker/`).
