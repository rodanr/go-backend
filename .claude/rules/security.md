---
paths:
  - "internal/platform/httpx/**"
  - "internal/platform/config/**"
  - "internal/platform/webhook/**"
  - "internal/platform/password/**"
  - "internal/platform/mail/**"
  - "internal/platform/ratelimit/**"
  - "internal/infra/**"
  - "internal/bootstrap/**"
  - "internal/features/*/app/**"
  - "internal/features/*/adapters/httpapi/**"
  - "db/**"
---

# Security rules

Written from the defects two independent reviews found. Each line is a class of bug that was really here; check your change against the ones that apply, and add a line when a review finds a new class.

**Configuration**
- A setting that safeguards depend on has **no default** (`APP_ENV`). A default must never be the weaker choice. Production-only checks refuse to start; they do not log a warning.
- Validate every URL and address that reaches a security decision: TLS mode on *every* database URL, a plain `SMTP_FROM`, `https` for `PUBLIC_URL` in production. A substring check (`strings.Contains(url, "sslmode=disable")`) is not validation.
- Secrets never reach logs, errors or job arguments. A log line for a failed job carries kind, attempt and the error, never the arguments.

**The HTTP edge**
- Anything that identifies a client (IP, token) is derived once, in one place (`httpx.ClientIP`), counting from the trusted side across all header lines. Never `Header.Get` on a forwarding header.
- Throttle **before** the expensive step (hashing, token lookup, body buffering), per client IP, and fail closed when the limiter cannot decide.
- Every read of a request body is bounded, including by libraries you did not write (the contract validator buffers the body: its errors must still become 413). Check what a library does with an oversized, truncated or malformed input, in a test.
- Errors to clients are fixed strings plus a code and, for validation, the property name. Never echo input or a library's error text (type names, values).
- Middleware that reads the request (`r.Pattern`, context values, the body) must be tested **through the production composition**: behind the nested mux, after a middleware that copies the request. A test of the middleware alone proved the access log right while it logged `/v1/` for every API call.
- A 405 has `Allow`; a 429 and a 503 have `Retry-After`; a 401 has `WWW-Authenticate`.

**Accounts and tokens**
- Lock order is user row first, token row second, everywhere. A flow that locks them the other way deadlocks against the others.
- Anything that lets a stranger trigger email to an address, or replace pending state of an address, has a per-address limit (signup, reset). Silent drops answer exactly like success.
- Every guess a client can make at a secret (password at sign-in, at password change, at email verification) counts toward the same lockout.
- A session has an absolute lifetime; refresh must not extend it.
- Emails and note content are personal data: events, job rows and logs carry ids only. Queued mail is the one bounded exception (ADR 0009) and its retries end when its token does.
- A background job that fails to hand off an effect (an email) **returns the error** so it is retried; swallowing it marks the job done and loses the effect.

**Signatures and parsers**
- Never build a signed message by joining fields with a character that can occur in them (`.` in event types). Use a separator the transport cannot carry (newline in a header value) or length prefixes, and add a test that moves the boundary.
- A parser of untrusted input is canonical: one value has one spelling (cursors, ids, emails, `If-Match`), and it has a `Fuzz` target listed in `scripts/fuzz.sh`.
- Bound memory by what the *stored or sent* data asks for (hash parameters, body sizes), not by trust in where it came from.

**Database**
- The runtime role has the least it needs. Anything it must not be able to do (rewrite or erase the audit log) is a revoked privilege **plus** a test that the statement fails as that role, and the one door it needs (retention) is a function whose limits it cannot change.
- Readiness checks every embedded migration, not the highest number.
- `UPDATE`/`DELETE` have `WHERE` and batch limits; cleanup loops run until nothing is left, bounded by the context and a high ceiling, not by a small constant.

**Documentation**
- A guarantee in `docs/security.md` is followed by a bracketed `tests:` list. If you cannot name the test, you cannot make the claim: write the test or weaken the sentence.
