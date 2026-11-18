# 0007 First-party opaque-token auth

- Status: accepted (built; external security review still required before real users)
- Date: 2026-11-18

## Context

Projects need secure signup, signin, logout and token refresh. No mature, embeddable, free Go library covers this; Kratos is a separate service, Zitadel is AGPL, authboss is cookie-oriented.

## Decision

A first-party `identity` module: argon2id with a cap on concurrent hashes, opaque 32-byte tokens stored as SHA-256, ~15 minute access tokens, rotating refresh tokens with family reuse detection, email verification, password reset, invite-only signup by default (`SIGNUP_MODE`), per-IP, per-address and per-account rate limits (counted in Postgres, shared across instances), an auth audit log. Bearer tokens only (no cookies, so no CSRF surface). Hidden behind an `Authenticator` interface so it can be swapped for OIDC.

## Consequences

Auth is the riskiest code in the template: it ships with a dedicated security test suite and needs an external review before real users' data (docs/security.md). OAuth login and cookie sessions are extensions.

## Alternatives considered

Delegating to an identity provider (adds an external dependency per project); JWT access tokens (revocation is harder).
