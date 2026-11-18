# Template changelog

Projects created from this template record the `TEMPLATE_VERSION` they started from.
Use this log to cherry-pick later fixes. Format: [Keep a Changelog](https://keepachangelog.com/).

## [Unreleased]

## [0.4.0]

- Changed (breaking layout, ADR 0011): one sub-package per layer. `internal/<m>` is now only the entity (rules, domain errors, the `Repository` interface in `repository.go`); use cases, ports, jobs, event subscribers and mail helpers move to `internal/<m>/service`. `NewService` is now `service.New`, imported in bootstrap as `<m>svc`. The repository imports only the entity package and never `service`. Job kinds, subscriber names, event names and error codes are unchanged. To adopt in a project derived from 0.3.0: move use-case files into `<m>/service`, move the `Repository` interface and its data types into `<m>/repository.go`, qualify entity names with the entity package, and update the archtest rules, `.claude/rules` and the scaffold templates from this version.
- Changed: files are named by role (`get_me.go`, `subscribers.go`, `jobs.go`, `notify.go`, `password_policy.go`) and each feature has a `doc.go` that explains its folders.
- Changed: OpenAPI tooling configs moved under `api/` (`api/redocly.yaml`, `api/codegen/server.yaml`, `api/codegen/client.yaml`); `make gen` passes them explicitly.
- Changed: `architecture-reviewer`, the `add-*` skills and the path-scoped rules (`entity.md` and `service.md` replace `feature.md`) describe the new layout; lint scopes the pgx ban to service packages.
- Added: a "Repository map" in `README.md` and `docs/architecture.md`.

## [0.3.0]

- Changed (breaking layout): features are now package by feature with handler -> service -> repository (ADR 0010). `internal/<m>` holds the entity and service; `repository/`, `handler/` and `events/` are subpackages. Removed `app/`, `httpapi/`, `postgres/`, `State`/`Rehydrate`, `View`, `Cmd`/`Query` names and `PullEvents`; use cases return the events they cause. Bootstrap wiring is one `wire_<m>.go` per feature. Projects created from 0.2.0 do not migrate automatically.
- Added: architecture checks for Repository fakes and entity field writes, `testutil.EventRecorder`, docs (`docs/README.md`, `request-walkthrough.md`, `platform.md`) and the "where do I write what" table.

## [0.2.0]

- Added: `notes` reference module, OpenAPI 3.1 + sqlc pipeline, `identity` module, River jobs with a transactional event outbox, queued SMTP mail, webhook receiver, module scaffolder, Claude skills and review agents, ADRs 0001-0009.

## [0.1.0]

- Initial skeleton: platform packages, architecture tests, Claude Code setup, CI, Docker.
