# 0016 Practical domain-driven design: a few tactical patterns, no extra layers

- Status: accepted (amended by [0017](0017-domain-and-service-packages.md): where it says feature root, value objects, aggregates, domain services and policies live in `domain/`, and use cases in `service/`)
- Date: 2026-11-29

## Context

The template should keep working when business logic grows complicated. Most domain-driven design vocabulary is already present under other names: a feature is a bounded context, `Repository.Update` locks and saves one aggregate per transaction, `events/` plus the outbox carry domain events, and ports plus adapters are the anti-corruption layer. What is missing is guidance for the cases `notes` does not exercise, and a clear statement of what we will not adopt, because heavy ceremony adds the cognitive load this template is meant to remove (ADR 0015).

## Decision

We adopt these patterns, documented with examples in `docs/modelling.md`:

- **Value objects**: an immutable type with a validating constructor, one file at the feature root, as soon as a primitive carries a rule (money, quantity, a status that moves only forward).
- **Aggregates with children**: child collections are **unexported**, changed only through methods on the root, and rebuilt from storage with a `Load<Entity>(...)` function in the entity file that `postgres/mapping.go` calls. One `Repository.Update` covers one aggregate per transaction; other aggregates are referenced by id.
- **Domain services**: a pure function in a root file for a rule that spans two entities of one feature. No I/O; it takes values.
- **Policies**: an interface or strategy value passed into an entity method for rules that vary (plan, tenant).
- **Ubiquitous language**: each feature's `README.md` has a short glossary, used the same way in code, the API and the docs.

We do **not** adopt:

- separate `application/`, `domain/` and `infrastructure/` folders: the three-way split is what ADR 0015 removes, and it adds files without adding checks the architecture test does not already make;
- a CQRS or command bus: this is not CQRS (AGENTS.md); `docs/extending.md` has a recipe for a read model when reads genuinely diverge;
- event sourcing: events are integration messages here, not the source of truth;
- generic repositories: each feature's `Repository` states exactly the operations its use cases need.

When one feature holds several aggregates with separate languages, split it into sub-features (ADR 0014) instead of adding layers.

## Consequences

Developers get a vocabulary and a few worked patterns for complex logic without a heavier folder structure. Unexported child collections mean the entity file grows a `Load` function per aggregate with children. The simple-entity case (`notes`) keeps exported scalar fields, a deliberate trade-off: the type-aware architecture check, not visibility, protects them.

## Alternatives considered

- **Full tactical DDD with application and infrastructure layers.** Familiar to many teams, but it re-adds the packages ADR 0015 removes.
- **No guidance until a feature needs it.** Cheapest now, but people reach for generic helpers or shared entities under deadline pressure; writing the patterns down once is cheaper than undoing that.
