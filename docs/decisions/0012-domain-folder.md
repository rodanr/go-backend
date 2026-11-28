# 0012 A feature folder holds only sub-packages: the entity moves to `domain/`

- Status: superseded by [0015](0015-business-code-at-feature-root.md) (supersedes the "the feature root package is the entity" part of [0011](0011-layer-subpackages.md); the rest of 0011 stands; the "no `worker/` package yet" alternative is superseded by [0013](0013-worker-package.md))
- Date: 2026-11-19

## Context

ADR 0011 gave each feature one package per layer but kept the entity in the feature's root package. In the tree that left plain Go files (`user.go`, `email.go`, `errors.go`, `repository.go`, `doc.go`) next to the layer folders, so a feature looked half organised and a reader could not tell at a glance which file belonged to which layer.

## Decision

A feature folder contains **only sub-packages** (and a `README.md`):

```
internal/<m>/domain/      entity, value types, domain errors and codes, the Repository interface and its data types
internal/<m>/service/     use cases, ports, jobs and event subscribers
internal/<m>/repository/  Repository over Postgres
internal/<m>/handler/     HTTP handlers
internal/<m>/events/      public event contract
```

- `domain` is the old root package renamed, with the same rules: it imports only the standard library, `platform/errs`, `platform/ids` and its own `events`, and owns the `Repository` interface. Inside a feature nothing needs an import alias (`domain.User`, `service.New`).
- The architecture test fails on any Go package in a feature's root and requires `domain`, `service` and `handler`.
- `README.md` replaces `doc.go` as the per-feature map.
- Nothing else changes: the flow is still handler -> service -> domain, with the repository implementing `domain.Repository`; job kinds, subscriber names, event names and error codes are untouched.

## Consequences

Every feature looks the same: five folders and a README. Imports gain one path segment (`internal/notes/domain`). Derived projects move the root package files into `domain/` and qualify the names (see the 0.4.0 changelog).

## Alternatives considered

- **Keep the entity in the root package** (0011): the loose files are the thing readers found confusing.
- **A `worker/` package for jobs and subscribers**: a sixth folder for one feature to move four small types; revisit when a second feature has background jobs.
- **Splitting identity into sub-features**: shared transactions and a 20-method `Repository` make it costly; the growth rule in `docs/architecture.md` stays the trigger.
- **CQRS command and query handler structs (Wild Workouts style)**: about three types per use case would multiply the struct count; already rejected in 0010. Our layers map onto theirs (`domain`, `app` = `service`, `adapters` = `repository`/`integrations`, `ports` = `handler`).
- **A `models` or `dto` folder**: forbidden by AGENTS.md; types stay next to the code that uses them.
