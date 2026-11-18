# 0005 Store.Update write path and transactional outbox

- Status: accepted; amended by [0010](0010-package-by-feature-handler-service-repository.md): `Store.Update` is now `Repository.Update` and its closure returns the events instead of the entity recording them. Everything else stands.
- Date: 2026-11-18

## Context

Lost updates, forgotten events and side effects inside transactions are the classic bugs in this kind of code, and agents repeat them.

## Decision

All single-aggregate writes go through `Store.Update(ctx, id, fn)`: lock with `FOR NO KEY UPDATE`, run a pure closure, save, publish recorded events in the same transaction. `pg.InTx` retries only deadlocks (40P01) up to three times, so closures must be re-runnable. Events become River jobs inserted in the same transaction (outbox). Optimistic locking is an opt-in variant that needs an ADR.

## Consequences

Each write holds a row lock briefly. No savepoints, so errors abort the transaction visibly. Event payloads are versioned envelopes; subscribers must be idempotent.

## Alternatives considered

Optimistic version checks by default (more retry code in every use case); in-process event bus (events lost on crash); calling third parties inside the transaction (holds locks, not atomic).
