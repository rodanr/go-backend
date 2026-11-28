# 0011 One sub-package per layer: entity, service, repository, handler

- Status: superseded by [0015](0015-business-code-at-feature-root.md) (supersedes the feature-shape part of [0010](0010-package-by-feature-handler-service-repository.md); the handler -> service -> repository flow and every other rule in 0010 stand). The "feature root package is the entity" part is superseded by [0012](0012-domain-folder.md): the entity now lives in `<m>/domain`.
- Date: 2026-11-19

## Context

ADR 0010 put the entity and the service in the feature's root package, with `repository/` and `handler/` beside them. In practice that made the service, the layer people look for first, the one without a folder. `internal/identity` held 24 files in one directory: rules (`user.go`), use cases (`login.go`), job and subscriber code (`cleanup.go`, `audit.go`) and ports side by side, and a reader could not tell a rule from a step without opening the file. The architecture test also had to treat the root package as two layers at once.

## Decision

Package by feature with **one sub-package per layer**:

```
internal/<m>/             entity: structs, rule methods, value types, domain errors and codes,
                          the Repository interface and the plain data types it uses
internal/<m>/service/     use cases (one file each), Service/Config/New, ports for third parties,
                          job workers, event subscribers
internal/<m>/repository/  Repository over Postgres; the only importer of gen/db/<m>
internal/<m>/handler/     HTTP handlers (mapping only); the only importer of gen/api
internal/<m>/events/      public, versioned event contract
```

- Dependencies point inward: `handler -> service -> entity <- repository`. The repository imports only the entity package and implements `<m>.Repository`; it never imports `service`.
- The entity package owns the `Repository` interface (the domain defines what it needs from storage). The no-hand-written-fake rule from 0010 stands and now reads the interface from `<m>/repository.go`.
- The entity package may import only the standard library, `platform/errs`, `platform/ids` and its own `events`.
- The constructor is `service.New(...)`. `service.Service` repeats the package name, which AGENTS.md otherwise forbids; it is the one accepted exception because readers expect it. Bootstrap imports the package as `<m>svc`.
- Files are named by role: use cases by verb (`login.go`), job workers `jobs.go`, event subscribers `subscribers.go`, outgoing mail helpers `notify.go`. A `doc.go` in each feature explains the folders.
- The architecture rules in `internal/archtest`, the scaffolder (`tools/newmodule`), lint scopes, `.claude` rules, skills and agents and the docs follow this layout.
- API tooling configs move into `api/` (`api/redocly.yaml`, `api/codegen/`) to declutter the repository root. `sqlc.yaml` and `migrations/` stay at the root: sqlc resolves paths relative to its config file, and goose and the embedded migrations package expect that location.
- Job kinds, event names, subscriber names and error codes do not change; queued jobs and stored audit rows keep working.

## Consequences

Four packages per feature plus `events`, and the service layer is visible in the tree. The entity package is now small and pure, which the architecture test can enforce. Derived projects must move their use cases into `<m>/service` and the `Repository` interface into `<m>/repository.go` (see the 0.4.0 changelog). Tests of use cases move to package `service_test`.

## Alternatives considered

- **`internal/modules/<m>`**: "module" means `go.mod` in Go, and features sit directly under `internal/` in most Go projects.
- **Rename `bootstrap`**: the name is clear and common; renaming it is churn without clarity.
- **Move `sqlc.yaml` and `migrations/` under `db/`**: breaks sqlc's relative paths and adds `../` everywhere.
- **Keep one package and only rename files**: cheaper, but the layer boundary stays invisible and unenforced.
- **Split `identity` into sub-features now**: the entity is shared by every use case; the split rule in `docs/architecture.md` (about 15 files or 3,000 lines) is the trigger for later.
