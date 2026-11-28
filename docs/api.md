# API conventions

Decided up front because clients depend on them and they are expensive to change later. These rules apply from the first endpoint.

- **Versioning:** every route is under `/v1`. Evolve additively. A breaking change fails the oasdiff CI job, needs the `breaking-api` label and an ADR.
- **Errors:** `application/problem+json` (RFC 9457) with `type`, `title`, `status`, `detail`, a stable machine-readable `code`, `request_id`, and optional field-level `errors[]`. Codes are `resource.not_found`-style names defined in `internal/platform/errs/codes.go` (shared) and `"<feature>.<reason>"` in each feature. A published code is never renamed.
- **Timeouts and retries.** A `504` (`request.timeout`) means the request ran out of time, not that nothing happened: a write that was already committed when the deadline hit still stands. Clients retry a timed-out write with `If-Match` (so a repeated update cannot overwrite a newer one) or re-read the resource first.
- **Status mapping** (`httpx.StatusFor`): invalid input 422 (malformed requests rejected by the spec validator are 400), unauthenticated 401, forbidden 403, not found 404, conflict 409, rate limited 429, unavailable 503, request timeout 504 (`request.timeout`, from `REQUEST_TIMEOUT`), everything else 500 with a generic body.
- **Pagination:** opaque keyset cursors. Query `limit` and `cursor`; response `next_cursor` (absent on the last page). Never offset pagination.
- **Concurrency:** resources return `ETag` (from `version`); updates accept `If-Match` and answer 412/409 on mismatch.
- **Request ids:** every response carries `X-Request-Id`; a valid inbound UUID is honoured, anything else is replaced.
- **Auth:** `Authorization: Bearer <access token>`; operations are secured by default and a public operation declares `security: []`.
- **Limits:** request bodies are capped (1 MiB default) and read/header timeouts are set on the server.
