# 0004 goose, forward-only migrations (Atlas rejected)

- Status: accepted (one-time baseline squash on 2026-11-29: [0018](0018-squash-migrations-to-a-baseline.md))
- Date: 2026-11-18

## Context

We need safe, reviewable, free schema management that works under several instances starting together.

## Decision

goose (library, embedded SQL files, session advisory lock) applies migrations with `app migrate` as the schema owner. Migrations are forward-only and immutable once merged; each starts with `SET lock_timeout`; risky changes follow expand/contract. `make migration` creates the next numbered file. River's own SQL will be vendored into goose files so there is one ordered history.

## Consequences

Production never rolls back; the Down section exists only so tests can prove the schema builds. Migration linting (squawk) and schema drift checks are added with the codegen pipeline in Step 2.

## Alternatives considered

Atlas: its migration linter moved to a paid plan and the default binary has a restrictive licence. golang-migrate, dbmate, tern: no advantage for this setup.
