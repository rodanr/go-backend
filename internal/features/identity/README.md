# identity

First-party authentication, accounts, sessions, invitations, and auth audit logging.

## Feature shape (Hexagonal + CQRS)

| Folder | What lives there |
| --- | --- |
| `domain/` | Pure business rules: encapsulated `User` aggregate (`user.go`), `Email` value object (`email.go`), `PasswordPolicy` (`password_policy.go`), token prefixes (`token_prefixes.go`), value types (`types.go`), domain events (`events.go`), and error codes (`errors.go`). Zero I/O. |
| `app/` | Application facade (`app.go`) grouping `Commands`, `Queries`, and `Config` into `Application`. |
| `app/command/` | Focused write use cases (signup, login, refresh, logout, verify email, password reset, change password, delete account, revoke session, admin commands, cleanup, record audit), each colocating its command struct, handler contract, and consumer-side persistence interfaces. Uses `tx.Manager`, `events.Publisher`, and `mail.Enqueuer` directly. |
| `app/query/` | Read-only use cases (`get_me.go`, `list_sessions.go`, `authenticate.go`) colocating each query struct, view DTO (`AccountView`, `SessionView`), and narrow read-model interface. Reads project directly to view DTOs without ever loading `password_hash`. |
| `adapters/postgres/` | Outbound persistence adapter implementing write persistence (implicitly via `domain/`) and read projections (`app/query/`) over Postgres + sqlc. Never imports `app/` or `app/command/`. |
| `adapters/httpapi/` | Inbound HTTP adapter (`accounts.go`, `sessions.go`, `passwords.go`) calling `app.Application` handlers only. |
| `adapters/worker/` | Inbound async adapter registering periodic cleanup, password-reset worker, and audit log event subscribers over `app.Commands`. |
| `events/` | Public, versioned integration event contract other features may import. |

## Language

| Term | Meaning |
| --- | --- |
| account / user | One registered email address with credentials, verification status, login backoff state, and deletion tombstone. |
| session | A signed-in device backed by opaque hashed access and single-use rotating refresh tokens. |
| invitation | A single-use code bound to one email address for invite-only registration. |
| tombstone | A deleted account whose PII is erased while its ID remains for foreign-key and audit-log integrity. |

## Talks to

- **Calls:** nothing in other features.
- **Publishes:** `identity.user_registered`, `identity.email_verified`, `identity.password_changed`, `identity.login_succeeded`, `identity.login_failed`, `identity.account_deleted` (IDs only, never personal data).
- **Listens to:** its own published events to append to the immutable auth audit log.
