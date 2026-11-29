# API conventions

Decided up front because clients depend on them and they are expensive to change later. These rules apply from the first endpoint.

- **Versioning:** every route is under `/v1`. Evolve additively. A breaking change fails the oasdiff CI job, needs the `breaking-api` label and an ADR.
- **Errors:** `application/problem+json` (RFC 9457) with `type`, `title`, `status`, `detail`, a stable machine-readable `code`, `request_id`, and optional field-level `errors[]`. Codes are `resource.not_found`-style names defined in `internal/platform/errs/codes.go` (shared) and `"<feature>.<reason>"` in each feature. A published code is never renamed.
- **Timeouts and retries.** A `504` (`request.timeout`) means the request ran out of time, not that nothing happened: a write that was already committed when the deadline hit still stands. Clients retry a timed-out write with `If-Match` (so a repeated update cannot overwrite a newer one) or re-read the resource first.
- **400 or 422.** One rule, so a client handles each mistake one way. The contract (schema) decides **shape and hard size limits**: a wrong type, a missing required property, an unknown property (request schemas are closed: `additionalProperties: false`), a string over its `maxLength` are **400** `request.invalid`, with the offending property in `errors[].field` (`body.title`). The domain decides **what a value means**: an empty or blank title, a weak password, an invalid email are **422** with the feature's code. A request that is well formed can therefore be refused by the domain, never the other way round. Note that the contract does not check `format: uuid` itself: a malformed id in a path is rejected by the generated binder as 400 with a fixed message.
- **Status mapping** (`httpx.StatusFor`): invalid input 422 (malformed requests rejected by the spec validator are 400), unauthenticated 401, forbidden 403, not found 404, conflict 409, precondition failed 412 (stale `If-Match`), precondition required 428 (missing `If-Match`), body over the limit 413, rate limited 429 (`Retry-After`), unavailable 503 (`Retry-After`), request timeout 504 (`request.timeout`, from `REQUEST_TIMEOUT`), everything else 500 with a generic body. Any operation can answer 413, 429, 5xx and 405 (with `Allow`); the spec declares them once as each operation's `default` response.
- **Pagination:** opaque keyset cursors. Query `limit` and `cursor`; response `next_cursor` (absent on the last page). Never offset pagination.
- **Concurrency:** resources return `ETag` (from `version`). An update that replaces a resource (`PUT`) **requires** `If-Match` with an ETag this API issued: missing is 428, stale is 412, and `*` or a weak (`W/`) tag is 400. A blind overwrite is never the default.
- **Request ids:** every response carries `X-Request-Id`; a valid inbound UUID is honoured, anything else is replaced.
- **Auth:** `Authorization: Bearer <access token>`; operations are secured by default and a public operation declares `security: []`.
- **Limits:** request bodies are capped (1 MiB default) and read/header timeouts are set on the server. Every client IP is limited on `/v1/` as a whole (`API_RATE_LIMIT`, default 600 per minute) and tighter on `/v1/auth/` (`AUTH_RATE_LIMIT`).
- **Optional values are absent, not null.** `archived_at` and `next_cursor` are left out of the response when they have no value.

## Error codes

Stable: a published code is never renamed or reused (add a new one and deprecate the old).

| Code | Status | Meaning |
| --- | --- | --- |
| `request.invalid` | 400 | The request does not match the API contract (see "400 or 422") |
| `request.body_too_large` | 413 | Body over the 1 MiB limit |
| `request.method_not_allowed` | 405 | The path exists, the method does not (`Allow` lists the methods) |
| `request.rate_limited` | 429 | Too many requests (`Retry-After`) |
| `request.timeout` | 504 | The request ran out of time |
| `auth.unauthenticated` | 401 | Missing, malformed, expired or revoked access token |
| `auth.forbidden` | 403 | Known caller, not allowed |
| `resource.not_found` | 404 | No such resource, or not yours |
| `resource.conflict` | 409 | Clashes with current state |
| `resource.version_mismatch` | 412 | `If-Match` no longer matches |
| `resource.precondition_required` | 428 | `If-Match` is required and missing |
| `service.unavailable` | 503 | Overloaded or a dependency is down (`Retry-After`) |
| `internal` | 500 | Unexpected; the cause is in the server log under the `request_id` |
| `notes.invalid` | 422 | Title or body break a rule (`errors[]` names the field: `required`, `too_long`, `invalid_characters`) |
| `notes.archived`, `notes.already_archived` | 409 | Archived notes are read-only; archiving twice |
| `identity.invalid_email`, `identity.weak_password` | 422 | Signup and password input rules |
| `identity.invalid_credentials` | 401 | Every failed sign-in looks the same |
| `identity.email_not_verified` | 403 | Right password, address not confirmed yet |
| `identity.invalid_token`, `identity.invalid_invite`, `identity.invalid_refresh_token` | 422, 403, 401 | Unknown, expired or used token, invitation, refresh token |
| `identity.wrong_password`, `identity.password_mismatch` | 422 | Wrong current password; wrong signup password at verification |
| `identity.email_taken` | never sent | Signup answers 202 whether or not the address exists |

## Evolving the API

Additive changes only inside `/v1`: new optional request properties, new response properties, new operations, new error codes. Anything else (removing or renaming a property, tightening a constraint, a new required input, a changed status) is breaking: it needs the `breaking-api` label, an ADR and a new major path (`/v2`). To retire a route or property: mark it `deprecated: true` in the spec, send `Deprecation` and `Sunset` headers on it, announce the date, keep it for at least one release cycle, then remove it in the next major version.
