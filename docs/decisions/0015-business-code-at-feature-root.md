# 0015 Business code lives at the feature root; plumbing sits in `postgres/` and `httpapi/`

- Status: accepted (amended by [0017](0017-domain-and-service-packages.md): the root package is split again into `domain/` and `service/`; the rest stands; supersedes [0011](0011-layer-subpackages.md) and [0012](0012-domain-folder.md); amends [0010](0010-package-by-feature-handler-service-repository.md) and [0013](0013-worker-package.md): the `handler -> service -> repository` flow and the `worker/` package stay, the package boundaries move)
- Date: 2026-11-29

## Context

After ADR 0012 a feature was five or six packages (`domain`, `service`, `repository`, `handler`, `events`, optionally `worker`). The `notes` reference feature is about 700 lines in 14 files, and only about 280 of them are business logic. To add one endpoint a developer moves through handler, service, the `Repository` interface, the repository and its mapping, with import aliases (`notesrepo`, `identitysvc`) and a `service.Service` stutter at every call site.

The goal of this template is that people spend their time on features and business rules, not on plumbing. The layer boundaries were useful, but most of the cost was in the number of places to look, not in the boundaries themselves.

## Decision

A feature keeps **everything a developer writes by hand to express the business at the feature root**, in one package named after the feature. Code that translates to the outside world sits in two clearly named sub-packages that the scaffolder writes and that rarely change.

```
internal/<m>/              package <m>: entity, errors, Repository interface, Service, use cases, ports
  <entity>.go              entity and its rules
  repository.go            the Repository interface and its parameter types (owned by the consumer)
  service.go  <usecase>.go Service and one file per use case
  ports.go                 interfaces for third parties and for other features
  events/                  public, versioned event contract (unchanged)
  postgres/                package postgres: implements <m>.Repository; the only importer of internal/gen/db/<m>
  httpapi/                 package httpapi: strict-server handlers; the only importer of internal/gen/api
  worker/                  optional: job workers and event subscribers; they call the Service (unchanged, ADR 0013)
```

Call sites read naturally: `notes.NewNote`, `notes.NewService`, `notes.Repository`. Bootstrap imports the sub-packages with aliases; nothing else needs them.

### Rules, translated from the old layers

| Location | Rule (enforced by `internal/archtest`) |
| --- | --- |
| feature root | The old `service` rules: no `net/http`, no generated code, no integrations, no `bootstrap`, no `platform/pg` or `platform/httpx`, no own `postgres`/`httpapi`/`worker`. Another feature only through its `events`. |
| a root file with no `Service` method (entity, value object, errors, `Repository`, ports) | The old `domain` purity rule, now **per file**: only the standard library, `platform/errs`, `platform/ids` and the feature's own `events`. No clock, no SQL, no HTTP. |
| `postgres` | The old `repository` rules: the only importer of `internal/gen/db/<m>`; never imports `httpapi`, `worker`, integrations or other features, and never references the feature's `Service` or `NewService` (it must import the root to implement the `Repository`, so the rule is on what it uses). |
| `httpapi` | The old `handler` rules: the only feature importer of `internal/gen/api`; never imports `postgres`, `worker` or integrations; another feature only through its `events`. |
| `worker` | Unchanged; it calls the root `Service`. |

The "entity fields are assigned only in the entity and in `postgres/mapping.go`" rule is kept, and becomes type-aware (it needs type information because use cases now share a package with the entity). `golang.org/x/tools/go/packages` is added to the main module for this test only.

### Features working together

A feature never imports another feature's code, only its `events`. To use another feature's logic it declares a small interface in its own `ports.go` and bootstrap plugs the other feature in (an adapter in `internal/bootstrap/adapters.go` when the types differ). To react to something it subscribes to the other feature's events in `worker/`. A cross-feature port is tested with the real provider, never a fake of our own code (golden rule 7); the architecture test rejects such fakes.

## Consequences

- A new endpoint touches the spec, one rule in the entity, one use-case file, the mapping in `httpapi/`, and SQL only when needed. Reading a feature starts in one folder that holds only business code.
- Boundaries that used to be package boundaries inside the feature (entity vs use case) are now file-level checks. The entity-purity and field-write checks keep "rules live in entity methods" enforced; what imports cannot see (for example `postgres` calling a use case) is covered by the `architecture-reviewer` agent.
- `service.Service` becomes `<m>.Service`, the stutter exception of ADR 0011 goes away, and `New` is split into `NewNote`/`NewService` where a feature has both.
- The entity-field check is heavier to run (it loads packages with type information). It is measured when introduced.
- Revisit if a feature root grows past about 40 files: split it into sub-features (ADR 0014), do not add layers.

## Alternatives considered

- **Keep today's layers and only trim plumbing.** Less churn, but a new endpoint still touches four or five packages and the aliases stay.
- **One flat package per feature, including SQL and HTTP.** Fewest packages, but business and plumbing files mix in one folder, the generated-code boundaries (`gen/db`, `gen/api`) would no longer be enforceable by package, and `httpx`/`net/http` could leak into use cases.
- **A top-level `internal/features/<m>` folder.** Longer import paths for no gain at this size; revisit past about twelve features.
