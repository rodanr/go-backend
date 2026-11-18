# 0003 Postgres 18 only, UUIDv7 generated in Go

- Status: accepted
- Date: 2026-11-18

## Context

We target the latest Postgres and need aggregates and their events to know their identity before insert.

## Decision

PostgreSQL 18 is the only supported version. Primary keys are UUIDv7 generated in Go with the standard library `uuid` package (a [16]byte that pgx handles natively; verified round-trip), with `DEFAULT uuidv7()` kept as a safety net. Runtime role `app` has DML only; schema owner `app_owner` runs migrations; roles are created outside migrations.

## Consequences

IDs reveal creation time. PG 18 raises SQLSTATE 23001 for RESTRICT violations, mapped in `pg.ForeignKeyViolation`.

## Alternatives considered

Database-generated IDs: events and idempotency keys cannot reference the id before insert. google/uuid: unnecessary dependency now that the standard library has UUIDv7.
