# 0002 Contract-first OpenAPI and sqlc

- Status: accepted
- Date: 2026-11-18

## Context

APIs and database access should be generated from one source of truth so drift is impossible and agents get compile errors instead of silent mismatches.

## Decision

`api/openapi.yaml` is hand-written and authoritative; oapi-codegen generates the strict server interface and models into `internal/gen/api`. SQL is written by hand per module and sqlc generates typed code into `internal/gen/db/<m>`. Generated code is committed and never edited. Request validation uses the spec itself. OpenAPI 3.1 is used: the Step 2 spike showed redocly, oapi-codegen v2.8, kin-openapi and the validator all handle it, including nullable types as `type: [T, "null"]`. Responses are validated against the spec in end-to-end tests with `IncludeResponseStatus` enabled, because kin-openapi otherwise ignores undeclared status codes.

## Consequences

Generated code is reviewed as part of diffs (marked linguist-generated). sqlc cannot yet parse some PostgreSQL 18-only syntax, so those features stay out of sqlc-visible SQL until a release supports them.

## Alternatives considered

Code-first specs (drift risk); ogen (smaller ecosystem, harder to leave); an ORM (hides SQL, weaker locking control).
