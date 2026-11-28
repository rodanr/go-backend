# 0010 Package by feature: handler, service, repository

- Status: accepted (supersedes the module-shape part of [0001](0001-modular-monolith-and-module-shape.md); amends [0005](0005-store-update-and-transactional-outbox.md); the feature shape below is superseded by [0011](0011-layer-subpackages.md), the rest stands; amended by [0015](0015-business-code-at-feature-root.md))
- Date: 2026-11-19

## Context

The first shape (five packages per module, aggregates with `State`/`Rehydrate`, `View` read models, `Cmd`/`Query` names, `PullEvents`) was unfamiliar to most Go developers and confusing to read: it looked like CQRS without being CQRS, spread one feature across five folders and used several types for the same thing. People could not tell which file was which layer or where to write a change. The template is the starting point of many projects and is extended mostly by agents, so the most common, recognisable Go layout is worth more than a purer one.

## Decision

Package by feature with **handler -> service -> repository**, plain names, consumer-defined interfaces:

```
internal/<m>/             entity (plain struct + rule methods + validating constructor) and
                          service (use cases, one file each, plus the Repository interface)
internal/<m>/repository/  Repository over Postgres (SQL, locking, row mapping); only importer of gen/db/<m>
internal/<m>/handler/     HTTP handlers (mapping only); only importer of gen/api
internal/<m>/events/      public, versioned event contract; the only thing other features may import
```

- The entity has exported fields so the repository can load and save it; its rules live in methods and constructors, and nothing outside the entity file and `repository/mapping.go` assigns its fields (architecture test). No public use case returns the identity `User`, so the password hash cannot leak; `Account` is the read model.
- The service owns the `Repository` interface (moved to the entity package by [0011](0011-layer-subpackages.md)). Tests still run against real Postgres; a hand-written fake of a `Repository` fails the architecture test (this replaces the old "app uses the concrete Store" rule, which the package merge made impossible because of an import cycle).
- `Repository.Update(ctx, id, fn)` keeps ADR 0005's guarantees (row lock `FOR NO KEY UPDATE`, pure re-runnable closure, deadlock retry, outbox in the same transaction). The closure now returns the events the change caused instead of the entity recording them (`PullEvents`); the repository publishes them. An unmapped event fails the write.
- No CQRS vocabulary. A separate read model can be added inside one feature when reads and writes genuinely diverge (see `docs/extending.md`).
- Scale: past roughly 15 files or 3,000 lines a feature is split into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same layers; the architecture rules are extended to cover nested features when that first happens. Features interact only through events and small consumer-side interfaces, so a feature can become a service later.
- `internal/platform` stays small and feature-free; a new platform package needs a short ADR.

## Consequences

About three packages per feature and one file per use case. The entity and the service share a package (split by [0011](0011-layer-subpackages.md)), so the architecture test checks imports at the package level and adds source checks (no Repository fakes, no entity field writes outside the entity). `State`/`Rehydrate` and `View` are gone: one `Note` type serves reads and writes. Wiring lives in one `internal/bootstrap/wire_<m>.go` per feature.

## Alternatives considered

Keep five packages and rename only: leaves the duplicate types and the leaked read models. Three Dots Labs style (command/query handler structs, decorators, repository interfaces in the domain, mocks): more files and wiring, built for large teams and real read/write separation. Fully flat single package per feature: simplest, but loses the enforced separation of SQL and HTTP code from business logic.
