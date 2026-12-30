# 0022 Hexagonal (Ports & Adapters) + Lightweight CQRS feature layout

- Status: accepted (supersedes [0017](0017-domain-and-service-packages.md))
- Date: 2026-12-30

## Context

Under ADR 0017, business features sat flat under `internal/<name>/` alongside infrastructure folders (`platform`, `bootstrap`, `gen`, `archtest`, `testutil`), and larger features like `identity` accumulated a 25-file flat `service/` package with a god-`Service` struct and a 21-method kitchen-sink `domain.Repository` (even containing `QueueMail` to piggyback on Postgres transactions).

Additionally, placing outbound interfaces inside `app/` would force `adapters/postgres` to import `app/`, letting storage call use cases.

## Decision

1. **Business features live under `internal/features/<name>/`**, keeping business domains visually separate from shared platform, infra, and wiring code.
2. **Every feature uses one compiler-enforced Hexagonal + Lightweight CQRS shape**:
   - `domain/` — pure encapsulated aggregates (unexported fields, getters, behavior methods, internal domain events via `PullEvents()`, mechanical `Rehydrate...`), value objects, and domain errors. Imports only stdlib, `platform/errs`, and `platform/ids`.
   - `ports/` — explicit Hexagonal boundary with zero implementations: inbound command/query contracts & DTOs (`inbound.go`) and segregated outbound interfaces (`outbound.go`).
   - `app/command/` — focused write use cases implementing `cqrs.CommandHandler` / `cqrs.CommandResultHandler`. Never imports `app/query/` or `adapters/`.
   - `app/query/` — read-only use cases implementing `cqrs.QueryHandler`, projecting directly to lean DTOs without hydrating write aggregates or loading credentials (`password_hash`). Never imports `app/command/` or `adapters/`.
   - `adapters/httpapi/` and `adapters/worker/` — inbound adapters depending **only** on `ports/` (and `events/`).
   - `adapters/postgres/` — outbound persistence adapter depending on `domain/` and `ports/`, **never `app/`**.
   - `events/` — public, versioned integration event contract (sole cross-feature import).
3. **Lightweight CQRS decorators (`internal/platform/cqrs`)** wrap handlers with secret-safe structured logging (never logging command/query structs), Prometheus metrics (`cqrs_executions_total`, `cqrs_duration_seconds`), and OpenTelemetry spans. No reflection bus.
4. **Hexagonal testing pyramid**: fast Docker-free unit tests for `domain/`, `app/command/`, and `app/query/` using narrow in-memory fakes, paired with real-Postgres adapter tests and full-stack `internal/bootstrap/` E2E tests.

## Consequences

- Business rules and ports drive technical layers instead of Postgres driving domain shapes.
- The Go compiler and `internal/archtest` enforce every inward dependency boundary.
- `tools/newfeature` scaffolds the exact `internal/features/<name>/` layout and is verified by `make scaffold-smoke`.
