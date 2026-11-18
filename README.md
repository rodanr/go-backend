# go-backend

A minimal, production-minded template for an **API-only Go server**: modular monolith, Postgres 18, spec-first OpenAPI, free and open-source tooling only. It is the starting point for new projects, built to be extended by people and AI agents without the code turning into spaghetti.

> Status: feature-complete foundation. Platform packages, the `notes` reference module, first-party `identity` (signup, sign-in, rotating refresh tokens, password recovery, audit log), River-backed jobs with a transactional event outbox, queued email (SMTP adapter + fake), a generic webhook receiver, a module scaffolder, an OpenAPI 3.1 + sqlc pipeline with contract validation, architecture tests, Docker, CI and Claude Code skills and review agents. Before real users: get the auth code externally reviewed (`docs/security.md`). See `docs/architecture.md`.

## Quickstart (about 5 minutes)

Requirements: Go (see `go.mod`), Docker with Compose v2, `jq`, Node.js (for OpenAPI tooling later).

```sh
make setup     # install pinned tools + git hooks, create .env
make up        # Postgres 18 + Mailpit (dev mail catcher)
make migrate   # apply migrations as the schema owner
make dev       # run with hot reload on :8080
curl localhost:8080/readyz

# create your first account (invite-only signup is the default):
go run ./cmd/app admin create-user you@example.com   # reads the password from stdin
# or issue an invitation code for someone to sign up with:
go run ./cmd/app admin invite friend@example.com
```

`make doctor` diagnoses a broken setup. `make help` lists every target.

## Everyday commands

| Command | What it does |
| --- | --- |
| `make test-unit` | Fast loop, no Docker (under a second to a few seconds) |
| `make test` | Full suite against real Postgres, with race detector |
| `make check` | Everything CI runs: format, vet, lint, tests, vulnerability scan, tidy |
| `make gen` / `make gen-check` | Regenerate code from `api/` and SQL / fail if generated code is stale |
| `make module name=projects singular=project` | Scaffold a new feature (preview; `apply=1` writes) |
| `make migration name=add_x` | New forward-only migration |
| `make db-check` | Fresh Postgres 18: migrations, sqlc vet, squawk, schema snapshot |
| `make build` / `make image` | Binary / container image (distroless, non-root, ~23 MB) |

## Layout

```
api/                 OpenAPI contract and its tooling config (redocly.yaml, codegen/)
cmd/app/             the binary: serve | migrate | healthcheck | version
internal/<feature>/  business features, e.g. notes and identity: domain/, service/, repository/, handler/, events/, optional worker/ (folders only)
internal/platform/   shared infrastructure (config, pg, httpx, errs, health, ...)
internal/bootstrap/  composition root: one wire_<feature>.go each, the only place that knows all features
internal/archtest/   tests that enforce the architecture (wrong imports fail the build)
internal/testutil/   fresh migrated Postgres database per test
migrations/          goose SQL, forward-only
tools/rename/        turns this template into a new project
tools/newmodule/     scaffolds a new feature from the reference implementation
docs/                architecture, decisions (ADRs), operations
.claude/             Claude Code rules, hooks, skills for agent-driven development
```

### Where do I write what?

Every feature (`internal/notes` is the reference) is handler -> service -> repository, one package per layer (`<m>/domain` entity, `<m>/service`, `<m>/repository`, `<m>/handler`, `<m>/events`):

| I want to... | Write it in |
| --- | --- |
| change the API contract | `api/*.yaml`, then `make gen` |
| add a business rule | the entity: `internal/<m>/domain/<entity>.go` (a method) |
| add a use case (steps) | `internal/<m>/service/<usecase>.go` (one file each) |
| change SQL or saving | `internal/<m>/repository/` and its `.sql` file |
| map JSON/HTTP to a use case | `internal/<m>/handler/` |
| run work from a job or an event | the use case in `<m>/service`, registered in `<m>/worker` |
| call a third party | a port in `<m>/service/ports.go`, an adapter in `internal/integrations/<p>` |

Start with `docs/README.md` (reading order) and `docs/request-walkthrough.md` (one request, file by file).

## Start a new project from this template

```sh
make rename name=acme-api module=github.com/acme/acme-api          # preview
make rename name=acme-api module=github.com/acme/acme-api apply=1   # apply
```

or ask Claude Code to run the `/start-project` skill, which also handles the example module, fresh git history and choosing extensions. See `docs/extending.md` for what you can add later.

## Principles

- **Foundations only.** Anything not needed by every project is a documented recipe, not template code.
- **Free and open-source.** No paid service is required to build, test or run.
- **Mechanical guardrails over conventions.** Import rules, lint rules, hooks and CI catch mistakes; humans and agents get fast, specific feedback.
- **Decisions are recorded.** `docs/decisions/` explains why; changing a decision means a new ADR.

Proprietary: all rights reserved. Not published.
