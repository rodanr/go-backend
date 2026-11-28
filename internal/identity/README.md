# identity

Accounts and sessions: registration, sign-in, token refresh, email verification and password recovery.

## Files here

Everything at the top of this folder is business code: open it to see what the feature does.

| File | What it holds |
| --- | --- |
| `user.go`, `email.go`, `password_policy.go` | The entity `User`, the `Email` value and the password policy, with their rules. Pure Go: no database, no HTTP, no clock. |
| `errors.go`, `tokens.go` | Error codes (`identity.<reason>`) and the token prefixes. |
| `repository.go` | The `Repository` interface and its parameter types: what the use cases need from storage. |
| `service.go` and one file per use case | `Service`, `Config`, `NewService`, and the use cases (`login.go`, `signup.go`, `refresh.go`, ...), including those that background work runs (`cleanup.go`, `audit.go`). They orchestrate; the entities decide. |
| `ports.go`, `notify.go` | Interfaces for the password hasher and the mailer, and the outgoing mail. |

Plumbing sits in sub-folders you rarely open:

| Folder | What lives there |
| --- | --- |
| `postgres/` | `Repository` over Postgres: SQL (`identity.sql`), locking, row mapping. The only importer of `internal/gen/db/identity`. |
| `httpapi/` | HTTP handlers: JSON <-> use case inputs, nothing else. The only importer of `internal/gen/api`. |
| `worker/` | Background entry points: the job workers and the event subscribers. They only call use cases, like `httpapi` does for HTTP. |
| `events/` | The public event contract other features may import. |

Where do I write what?

| I want to... | Write it in |
| --- | --- |
| add a rule about emails, passwords or lockout | `user.go`, `email.go` or `password_policy.go` |
| add a use case (a sequence of steps) | its own file here |
| change SQL, saving or locking | `postgres/` and `postgres/identity.sql` |
| map JSON/HTTP to a use case | `httpapi/` |
| react to a job or an event | `worker/` (it calls a use case) |
| change the API contract | `api/*.yaml`, then `make gen` |

A request flows httpapi -> use case -> entity rules -> `Repository` (postgres) -> database.

## Language

| Term | Meaning |
| --- | --- |
| user | An account, identified by a verified-or-not email address. |
| session | One sign-in: an access token plus a single-use refresh token. Reusing a refresh token revokes the session. |
| invite | A single-use code that lets an email address sign up when signup mode is `invite`. |

## Talks to

- **Calls:** the mailer (a port; bootstrap queues the email as a job) and the password hasher.
- **Publishes:** `identity.user_registered`, `identity.email_verified`, `identity.password_changed`, `identity.login_succeeded`, `identity.login_failed` (see `events/`).
- **Listens to:** its own events, to write the audit log (`worker/`).
