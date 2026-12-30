# identity

First-party authentication, accounts, sessions, invitations, and auth audit logging.

## Feature shape (Hexagonal + CQRS)

| Folder | What lives there |
| --- | --- |
| `domain/` | Pure business rules: encapsulated `User` aggregate (`user.go`), `Email` value object (`email.go`), `PasswordPolicy` (`password_policy.go`), token prefixes (`token_prefixes.go`), domain events (`events.go`), and error codes (`errors.go`). Zero I/O. |
| `ports/` | Explicit Hexagonal boundary (zero implementations): inbound command/query contracts & view DTOs (`inbound.go`) and segregated outbound ports (`outbound.go`: `UserRepository`, `SessionStore`, `EmailTokenStore`, `InviteStore`, `AuditRecorder`, `Cleaner`, `AccountReader`, `SessionReader`, `TokenAuthenticator`, `PasswordHasher`). |
| `app/command/` | Focused write use cases (signup, login, refresh, logout, verify email, password reset, change password, delete account, revoke session, admin commands, cleanup, record audit). Uses `tx.Manager`, `events.Publisher`, and `mail.Enqueuer` directly — never `QueueMail` on a repository. |
| `app/query/` | Read-only use cases (`get_me.go`, `list_sessions.go`, `authenticate.go`). Reads project directly to view DTOs without ever loading `password_hash`. |
| `adapters/postgres/` | Outbound persistence adapter implementing write, atomic single-use, and read ports over Postgres + sqlc. Never imports `app/`. |
| `adapters/httpapi/` | Inbound HTTP adapter (`accounts.go`, `sessions.go`, `passwords.go`) calling inbound `ports/` handlers only. |
| `adapters/worker/` | Inbound async adapter registering periodic cleanup, password-reset worker, and audit log event subscribers. |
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
