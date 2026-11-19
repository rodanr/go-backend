# Template changelog

Projects created from this template record the `TEMPLATE_VERSION` they started from.
Use this log to cherry-pick later fixes. Format: [Keep a Changelog](https://keepachangelog.com/).

## [Unreleased]

- Changed: the README and docs are rewritten in plainer language. Added `docs/glossary.md`, a documentation index with a suggested reading order, and list formats for the architecture rules and known security limits. No behaviour change.

- Fixed (security): per-IP rate limits key IPv6 clients by their /64 and treat IPv4-mapped addresses as the IPv4 they carry. Before, a client with an IPv6 prefix could rotate source addresses and never meet the limit on `/v1/auth/*`.
- Changed: the login lockout is described accurately (a locked account refuses the correct password; a password reset is the recovery path and now has a test). `docs/extending.md` gains login-hardening and refresh-retry recipes for projects that want a different trade-off.
- Added: recipes in `docs/extending.md` for OpenTelemetry, metrics, CORS, idempotency keys, multi-tenancy, OAuth login, cookie sessions with CSRF, TOTP multi-factor authentication and a release workflow; `AGENTS.md` points agents to them.
- Changed (breaking for code using `platform/token` constants): the token prefixes moved from `platform/token` to `identity/domain` (`token.PrefixAccess` is now `domain.TokenPrefixAccess`, and likewise for `Refresh`, `Email` and `Invite`), so `platform` holds no feature knowledge. The prefix values are unchanged, so tokens already issued stay valid. `token.New` and `token.WellFormed` still take the prefix as an argument.
- Changed: `identity/repository` methods use the receiver `r`, like `notes` and the scaffold templates.

## [0.4.0]

- Changed (breaking layout, ADRs 0011 and 0012): one sub-package per layer, and a feature folder holds only sub-packages. `internal/<m>/domain` is the entity (rules, domain errors, the `Repository` interface in `repository.go`); use cases, ports, jobs, event subscribers and mail helpers are in `internal/<m>/service`; `repository`, `handler` and `events` are unchanged. There are no Go files directly in `internal/<m>`; a `README.md` describes the folders. `NewService` is now `service.New`, imported in bootstrap as `<m>svc`. The repository imports `domain` and never `service`. Job kinds, subscriber names, event names and error codes are unchanged. To adopt in a project derived from 0.3.0: move the entity files and the `Repository` interface into `<m>/domain`, move use-case files into `<m>/service`, qualify names with `domain.` / `service.`, replace `doc.go` with a README, and take the archtest rules, `.claude/rules`, skills and scaffold templates from this version.
- Changed: files are named by role (`get_me.go`, `subscribers.go`, `jobs.go`, `notify.go`, `password_policy.go`); `identity/service` tests are split by area (`signup_test.go`, `login_test.go`, `session_test.go`, `password_test.go`, `verify_email_test.go`, `helpers_test.go`).
- Changed: OpenAPI tooling configs moved under `api/` (`api/redocly.yaml`, `api/codegen/server.yaml`, `api/codegen/client.yaml`); `make gen` passes them explicitly.
- Changed: the architecture test requires `domain`, `service` and `handler` in every feature, rejects Go files in the feature folder, and checks for hand-written `Repository` fakes in non-test files too; `architecture-reviewer`, the `add-*` skills and the path-scoped rules (`domain.md` and `service.md` replace `feature.md`) describe the new layout; lint scopes the pgx ban to service packages.
- Added: an optional `<m>/worker` package (ADR 0013) for job workers and event subscribers; identity uses it. `Cleanup` and `RecordAudit` are now service use cases and the worker only calls them; bootstrap calls `worker.Register(jobReg, evReg, svc)`.
- Added: a "Repository map" in `README.md` and `docs/architecture.md`.

## [0.3.0]

- Changed (breaking layout): features are now package by feature with handler -> service -> repository (ADR 0010). `internal/<m>` holds the entity and service; `repository/`, `handler/` and `events/` are subpackages. Removed `app/`, `httpapi/`, `postgres/`, `State`/`Rehydrate`, `View`, `Cmd`/`Query` names and `PullEvents`; use cases return the events they cause. Bootstrap wiring is one `wire_<m>.go` per feature. Projects created from 0.2.0 do not migrate automatically.
- Added: architecture checks for Repository fakes and entity field writes, `testutil.EventRecorder`, docs (`docs/README.md`, `request-walkthrough.md`, `platform.md`) and the "where do I write what" table.

## [0.2.0]

- Added: `notes` reference module, OpenAPI 3.1 + sqlc pipeline, `identity` module, River jobs with a transactional event outbox, queued SMTP mail, webhook receiver, module scaffolder, Claude skills and review agents, ADRs 0001-0009.

## [0.1.0]

- Initial skeleton: platform packages, architecture tests, Claude Code setup, CI, Docker.
