# Security

## Implemented

- Request id sanitised (inbound ids accepted only as UUIDs); access logs use route patterns, never raw paths or query strings.
- Problem responses never include internal causes; panics return a generic 500 and log the stack.
- Security headers on every response (`nosniff`, `no-store`, restrictive CSP, no referrer); body size and header limits; server timeouts (slowloris).
- Database passwords are redacted in logged configuration; secrets may come from files (`*_FILE`).
- Forwarding headers are untrusted unless `TRUSTED_PROXY_HEADER` is set; the right-most entry is used.
- Least-privilege database roles; the runtime role cannot create or alter objects.
- Dependency vulnerability scan (govulncheck) and secret scan (Betterleaks) in hooks and CI; `.env` is never committed.

## Implemented in the `identity` module (ADR 0007)

- **Passwords:** argon2id (19 MiB, t=2, p=1, PHC format) with a cap on concurrent hashes; weaker stored hashes are upgraded on login. Policy is length (12 to 128 characters), not composition; breached-password checks are an extension.
- **Tokens:** opaque 256-bit secrets with recognisable prefixes, stored only as SHA-256 hashes. Access tokens live 15 minutes, refresh tokens 30 days. Refresh tokens are single use: presenting a used one revokes the whole session (theft signal). Revocation is immediate because every request joins the session.
- **No account enumeration:** every login failure (unknown email, wrong password, locked account, malformed email) returns the same 401 after the same hashing work; signup, password-reset requests and duplicate signups answer identically whether or not an address exists.
- **Throttling:** per-account exponential backoff (5 failures, 1 to 15 minutes, never a permanent lock) and a per-IP limit on `/v1/auth/*` (in memory, per process; trusted proxy header is opt-in). Guessing the "current password" counts as a login failure.
- **Sessions end** on logout, logout-all, password change and password reset.
- **Email tokens** are single use, purpose-bound (a verification token cannot reset a password), expire (24 h / 1 h) and a newer request supersedes older ones. A rejected new password does not burn the reset link.
- **Signup** is invite-only by default (`SIGNUP_MODE`); an invitation is bound to one address, single use, and consumed in the same transaction as the account.
- Operator actions are available only through `app admin`, never over HTTP; passwords are read from stdin.

Hardening from review: invite redemption happens before account creation so a bad invitation fails identically for registered and unregistered addresses; a repeat open signup for an *unverified* address replaces the pending password and re-sends the link (a squatter\'s password does not survive, a lost email cannot strand an address); the lockout also guards password change; login and password change re-check the stored hash under the row lock so a session is never created from a credential that was just reset; webhook signatures cover timestamp, event id and type; the audit log is append-only for the runtime role and stores user ids, not email addresses.

Known limits: in open-signup mode a squatter who registers a victim\'s address can still get the victim to verify an account that has the squatter\'s password if the victim clicks that first email and never signs up themselves (invite-only, the default, is immune); the timing of login and password-reset differs slightly between existing and unknown addresses (extra database writes), which the equal-hashing work does not hide completely; the rate limiter is per process; no MFA; queued email jobs briefly hold single-use tokens in the database (ADR 0009); the audit log is written by an event subscriber, so entries appear moments after the action, not inside the request.

**Before a project stores real users' data, get the auth code externally reviewed.** The module ships with a dedicated test suite, which is not a substitute.

## Webhooks and mail

- Webhooks: signature verified over the raw body before anything is recorded; a missing and a wrong signature are indistinguishable; bodies are size-limited; duplicate deliveries are acknowledged and processed once; no payloads are stored; the signature secret is never logged.
- Email: recipients and subjects are validated against header injection before queueing and again before sending; SMTP credentials are only sent over TLS; `SMTP_REQUIRE_TLS` must be true in production; the whole SMTP conversation has a deadline.

## Reporting

Private project: report issues to the maintainers directly.
