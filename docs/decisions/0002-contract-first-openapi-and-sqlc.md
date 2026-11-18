# 0002 Contract-first OpenAPI and sqlc

- Status: accepted
- Date: 2026-11-18

## Context

APIs and database access should be generated from one source of truth so drift is impossible and agents get compile errors instead of silent mismatches.

## Decision

`api/openapi.yaml` is hand-written and authoritative; oapi-codegen generates the strict server interface and models into `internal/gen/api`. SQL is written by hand per module and sqlc generates typed code into `internal/gen/db/<m>`. Generated code is committed and never edited. Request validation uses the spec itself. The OpenAPI version (3.0.3 vs 3.1) is decided by a spike in Step 2.

## Consequences

Generated code is reviewed as part of diffs (marked linguist-generated). sqlc cannot yet parse some PostgreSQL 18-only syntax, so those features stay out of sqlc-visible SQL until a release supports them.

## Alternatives considered

Code-first specs (drift risk); ogen (smaller ecosystem, harder to leave); an ORM (hides SQL, weaker locking control).
