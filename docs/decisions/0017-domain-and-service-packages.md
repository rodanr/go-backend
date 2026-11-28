# 0017 A feature has separate `domain/` and `service/` packages

- Status: accepted (amends [0015](0015-business-code-at-feature-root.md): the single feature root package is split again into `domain/` and `service/`; its `postgres/`, `httpapi/` and cross-feature rules stand. Also amends [0016](0016-practical-ddd-patterns.md): where it says feature root, value objects, aggregates, domain services and policies live in `domain/`, and use cases in `service/`)
- Date: 2026-11-29

## Context

ADR 0015 put the entity, its rules, the use cases, the error codes and the ports into one package at the feature root, to cut the number of places a developer has to look. Used for a day, two things showed up:

- **It reads as mixed.** `identity` had 27 Go files and four sub-folders at one level; a developer cannot tell a rule from a use case from plumbing without opening files. The owner said the domain and service code feel mixed and asked for the roles to be separated.
- **The compiler could not keep the boundaries.** With the entity and the use cases in one package, "the entity does no I/O" and "storage never calls a use case" are not import rules, because `postgres/` has to import the root to implement the `Repository`. To keep those guarantees we added per-file purity checks, a "no Service in an entity file" check and a "postgres must not use the Service" check, and an architecture review still found two regressions in them.

## Decision

Each feature has two packages for its own logic instead of one:

```
internal/<m>/            no Go files here, only README.md and sub-packages
  domain/   package domain    entity, value objects, errors, tokens, the Repository interface (pure: no I/O, no clock)
  service/      package service       Service, NewService, one file per use case, ports.go
  postgres/ httpapi/ worker/ events/    unchanged from ADR 0015
```

Call sites read `domain.Note`, `domain.NewNote`, `service.Service`, `service.NewService`. Names, error codes, event names, job kinds, SQL file names and generated code are unchanged.

| Package | Rule enforced by `internal/archtest` |
| --- | --- |
| `domain` | standard library, `platform/errs`, `platform/ids` and its own `events` only; third-party libraries and `net/http` are rejected |
| `service` | no `net/http`, generated code, integrations, bootstrap, `platform/pg`, `platform/httpx`, or its own `postgres`/`httpapi`/`worker`; another feature only through its `events` |
| `postgres` | may import `domain`, never `service`, `httpapi`, `worker`, integrations or another feature |
| `httpapi` | may import `service` and `domain`; never `postgres`, `worker` or integrations |
| `worker` | may import `service`, `domain` and `events`; never `postgres` or `httpapi` |

The per-file purity check, the "no Service in an entity file" check and the "postgres must not use the Service" check are deleted: the package boundary now says the same thing. The type-aware entity-write check, the port-fake check and the `Repository`-fake check stay.

### Why `service`, not `app`

The first draft called the package `app` (the hexagonal "application layer" name). The owner questioned it: this repository already calls these things services and use cases (the `Service` type, the docs, the glossary), so a folder named `app` holding "services" was a mismatch, and `app` says nothing about its content. `service` matches the vocabulary; the cost is the stutter above.

### Idiom, honestly

Go has no single canonical layout. The standard package layout (a root package plus sub-packages named after what they depend on, which is ADR 0015) and the hexagonal `domain`/`service` split are both established practice. This decision follows the owner's feedback and prefers boundaries the compiler enforces. Two deliberate caveats:

- The `Repository` interface lives in `domain/`, although AGENTS.md says interfaces belong to the consumer (here `service`). It is the standard hexagonal choice and the reason `postgres/` can implement it without importing `service/`.
- `service.Service` repeats the package name. This is the one accepted exception to the no-stutter rule, as it was in ADR 0011.

## Consequences

- A developer opens `domain/` for rules and `service/` for steps; plumbing stays in `postgres/` and `httpapi/`. The feature folder holds no Go files.
- Three heuristic archtest checks go away; the architecture is checked by plain import rules again.
- A feature has up to six packages and bootstrap aliases them (`notessvc`, `notespg`, `noteshttp`), the cost ADR 0015 tried to avoid.
- This is the third layout in three days. It should not change again without evidence from real features.

## Alternatives considered

- **Keep ADR 0015's single root package.** Fewest packages and the closest to the standard package layout, but the mixing stays and the extra checks stay.
- **Use cases at the root, entity in `domain/`.** Enforces entity purity with the compiler and reads as `notes.NewService`, but the root still mixes many use-case files with the plumbing folders.
- **One folder per capability (vertical slices).** Each slice is self-contained, but slices must share the entity and storage, which adds packages and cross-slice wiring.
- **Split `identity` into sub-features.** Keeps every folder small like `notes`, but splits tables, events and wiring (ADR 0014 reserves that for distinct aggregates).
