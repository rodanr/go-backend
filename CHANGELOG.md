# Template changelog

Projects created from this template record the `TEMPLATE_VERSION` they started from.
Use this log to cherry-pick later fixes. Format: [Keep a Changelog](https://keepachangelog.com/).

## [Unreleased]

## [0.3.0]

- Changed (breaking layout): features are now package by feature with handler -> service -> repository (ADR 0010). `internal/<m>` holds the entity and service; `repository/`, `handler/` and `events/` are subpackages. Removed `app/`, `httpapi/`, `postgres/`, `State`/`Rehydrate`, `View`, `Cmd`/`Query` names and `PullEvents`; use cases return the events they cause. Bootstrap wiring is one `wire_<m>.go` per feature. Projects created from 0.2.0 do not migrate automatically.
- Added: architecture checks for Repository fakes and entity field writes, `testutil.EventRecorder`, docs (`docs/README.md`, `request-walkthrough.md`, `platform.md`) and the "where do I write what" table.

## [0.2.0]

- Added: `notes` reference module, OpenAPI 3.1 + sqlc pipeline, `identity` module, River jobs with a transactional event outbox, queued SMTP mail, webhook receiver, module scaffolder, Claude skills and review agents, ADRs 0001-0009.

## [0.1.0]

- Initial skeleton: platform packages, architecture tests, Claude Code setup, CI, Docker.
