# Security

## Implemented

- Request id sanitised (inbound ids accepted only as UUIDs); access logs use route patterns, never raw paths or query strings.
- Problem responses never include internal causes; panics return a generic 500 and log the stack.
- Security headers on every response (`nosniff`, `no-store`, restrictive CSP, no referrer); body size and header limits; server timeouts (slowloris).
- Database passwords are redacted in logged configuration; secrets may come from files (`*_FILE`).
- Forwarding headers are untrusted unless `TRUSTED_PROXY_HEADER` is set; the right-most entry is used.
- Least-privilege database roles; the runtime role cannot create or alter objects.
- Dependency vulnerability scan (govulncheck) and secret scan (Betterleaks) in hooks and CI; `.env` is never committed.

## Planned with the `identity` module (ADR 0007)

argon2id with a cap on concurrent hashing, hashed opaque tokens, rotating refresh tokens with reuse detection, uniform-time login and generic errors, per-IP and per-account throttling, invite-only signup by default, auth audit log.

**Before a project stores real users' data, get the auth code externally reviewed.** The module ships with a dedicated test suite and an `auth-security-review` skill, which are not a substitute.

## Reporting

Private project: report issues to the maintainers directly.
