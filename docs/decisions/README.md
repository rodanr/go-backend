# Decision records

Architecture Decision Records in a short [MADR](https://adr.github.io/madr/) form. A decision is never edited away: to change one, add a new ADR that supersedes it and mark the old one `superseded by NNNN`.

| ADR | Decision | Status |
| --- | --- | --- |
| [0001](0001-modular-monolith-and-module-shape.md) | Modular monolith with one fixed module shape | accepted (shape superseded by 0010, then 0011) |
| [0002](0002-contract-first-openapi-and-sqlc.md) | Contract-first OpenAPI and sqlc | accepted |
| [0003](0003-postgres-18-and-app-generated-uuidv7.md) | Postgres 18 only, UUIDv7 generated in Go | accepted |
| [0004](0004-goose-migrations-forward-only.md) | goose, forward-only migrations (Atlas rejected) | accepted |
| [0005](0005-store-update-and-transactional-outbox.md) | `Store.Update` write path and transactional outbox | accepted (amended by 0010) |
| [0006](0006-stdlib-servemux-and-slog.md) | Standard-library ServeMux and slog | accepted |
| [0007](0007-first-party-auth.md) | First-party opaque-token auth | accepted (built, review pending) |
| [0008](0008-foundations-only-and-extensions.md) | Foundations only; everything else is an extension recipe | accepted |
| [0009](0009-jobs-events-and-mail.md) | River jobs, transactional event delivery, queued mail, webhooks | accepted |
| [0010](0010-package-by-feature-handler-service-repository.md) | Package by feature: handler -> service -> repository | accepted (feature shape superseded by 0011, split rule amended by 0014) |
| [0011](0011-layer-subpackages.md) | One sub-package per layer: entity, service, repository, handler | accepted (root-entity part superseded by 0012) |
| [0012](0012-domain-folder.md) | A feature folder holds only sub-packages: the entity moves to `domain/` | accepted |
| [0013](0013-worker-package.md) | Optional `worker/` package for job workers and event subscribers | accepted |
| [0014](0014-measurable-feature-split-rule.md) | The feature split trigger is 3,000 non-test lines, not a file count | accepted |
