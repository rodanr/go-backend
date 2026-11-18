# 0001 Modular monolith with one fixed module shape

- Status: accepted; the module shape in this record is superseded by [0010](0010-package-by-feature-handler-service-repository.md) (the modular monolith itself still stands)
- Date: 2026-11-18

## Context

The template is the starting point for many projects and is written mostly by AI agents. Inconsistent structure and leaky layers are the main source of bugs and maintenance cost.

## Decision

One deployable binary. Each business module has the same packages: domain (`internal/<m>`), `events`, `app`, `postgres`, `httpapi`. Dependencies point inward and are enforced by `internal/archtest`. Interfaces are declared by their consumer and exist only for third parties and cross-module reads; `app` uses the concrete `*postgres.Store`. DDD is used for aggregates, value objects, errors and events only; CQRS is by naming (commands vs queries), with no bus.

## Consequences

Every module costs about four packages plus mapping code, even for simple CRUD; the scaffolder generates it. Splitting a module into a service later is feasible because modules interact only through events and small ports. If a plain CRUD module proves too heavy, a slimmer shape needs a superseding ADR.

## Alternatives considered

Flat feature packages (saas-starter): least code but business rules drift into services next to SQL. Full DDD with repository interfaces, handler structs and decorators (Wild Workouts): more ceremony and wiring for agents to get wrong, with benefits (swappable storage) we do not need.
