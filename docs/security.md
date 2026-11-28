# Security

## Implemented

- Request id sanitised (inbound ids accepted only as UUIDs); access logs use route patterns, never raw paths or query strings.
- Problem responses never include internal causes; panics return a generic 500 and log the stack.
- Security headers on every response (`nosniff`, `no-store`, restrictive CSP, no referrer); body size and header limits; server timeouts (slowloris).
- Database passwords are redacted in logged configuration; secrets may come from files (`*_FILE`).
- Forwarding headers are untrusted unless `TRUSTED_PROXY_HEADER` is set; the right-most entry is used.
- Least-privilege database roles; the runtime role cannot create or alter objects.
- Dependency vulnerability scan (govulncheck) and secret scan (Betterleaks) in hooks and CI; `.env` is never committed.

## Implemented in the `identity` feature (ADR 0007)

- **Passwords:** argon2id (19 MiB, t=2, p=1, PHC format) with a cap on concurrent hashes; weaker stored hashes are upgraded on login. Policy is length (12 to 128 characters), not composition; breached-password checks are an extension.
- **Tokens:** opaque 256-bit secrets with recognisable prefixes, stored only as SHA-256 hashes. Access tokens live 15 minutes, refresh tokens 30 days. Refresh tokens are single use: presenting a used one revokes the whole session (theft signal). A client that retries a refresh after losing the response is signed out as well, so clients must serialise refreshes, store the new pair before using it, and treat a failed refresh as "sign in again". A short server-side reuse window is possible but weakens theft detection; see the recipe in `docs/extending.md`. Revocation is immediate because every request joins the session.
- **No account enumeration:** every login failure (unknown email, wrong password, locked account, malformed email) returns the same 401 after the same hashing work; signup, password-reset requests and duplicate signups answer identically whether or not an address exists.
- **Throttling:** per-account exponential backoff (5 failures, 1 to 15 minutes, never a permanent lock); a per-IP limit on `/v1/auth/*` and a per-address limit on logins (20 per 15 minutes, applied identically to known and unknown addresses) and on reset requests (3 per hour, silently dropped beyond that). All counters live in Postgres (`rate_limits`), so limits hold across instances; the limiter fails closed. The trusted-proxy header is opt-in. Guessing the "current password" counts as a login failure.
- **Sessions end** on logout, logout-all, password change and password reset.
- **Email tokens** are single use, purpose-bound (a verification token cannot reset a password), expire (24 h / 1 h) and a newer request supersedes older ones. A rejected new password does not burn the reset link.
- **Signup** is invite-only by default (`SIGNUP_MODE`); an invitation is bound to one address, single use, and consumed in the same transaction as the account.
- Operator actions are available only through `app admin`, never over HTTP; passwords are read from stdin.

### Hardening from review

- Invite redemption happens before account creation, so a bad invitation fails identically for registered and unregistered addresses.
- A repeat open signup for an *unverified* address replaces the pending password and re-sends the link.
- **Email verification requires the password chosen at signup.** Someone who registers another person's address cannot get the owner to activate that account, and a wrong password does not burn the link.
- Password-reset requests are queued and handled by a worker, so neither the response nor its timing depends on whether the address exists.
- The lockout also guards password change.
- Login and password change re-check the stored hash under the row lock, so a session is never created from a credential that was just reset.
- Webhook signatures cover the timestamp, event id and type.
- The audit log is append-only for the runtime role and stores user ids, not email addresses.

### Known limits

- **No multi-factor authentication.** It is an extension: TOTP behind the same `Authenticator` boundary (recipe in `docs/extending.md`).
- **Timing.** A wrong-password login for an existing account does slightly more database work than one for an unknown address. The equal hashing work and the shared per-address counter hide most of the difference, but not all of it.
- **Lockout can be abused.** Anyone who knows an address can keep that account locked: a locked account refuses even the correct password, and every new failure starts another window of up to 15 minutes. The per-address login budget (20 per 15 minutes) and the password-reset request budget (3 per hour) can be spent the same way. The owner's way back is the emailed password reset, which clears the lock (covered by a test). This is the price of the account-wide backoff, which protects against guessing spread over many addresses. If your project needs a different trade-off, follow the login-hardening recipe in `docs/extending.md`.
- **Per-IP limits.** IPv6 clients are keyed by their /64, because a client normally controls the whole prefix. Behind a proxy, `TRUSTED_PROXY_HEADER` must be set; otherwise every client shares the proxy's address and one budget.
- **Queued email jobs** briefly hold single-use tokens and, for resets, the address (ADR 0009).
- **Audit log timing.** It is written by an event subscriber, so entries appear moments after the action.

**Before a project stores real users' data, get the auth code externally reviewed.** The feature ships with a dedicated test suite, which is not a substitute.

## Webhooks and mail

- Webhooks: signature verified over the raw body before anything is recorded; a missing and a wrong signature are indistinguishable; bodies are size-limited; duplicate deliveries are acknowledged and processed once; no payloads are stored; the signature secret is never logged.
- Email: recipients and subjects are validated against header injection before queueing and again before sending; SMTP credentials are only sent over TLS; `SMTP_REQUIRE_TLS` must be true in production; the whole SMTP conversation has a deadline.

## Reporting

Private project: report issues to the maintainers directly.
