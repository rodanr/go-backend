<div align="center">

# go-backend

**A production-grade Go backend starter template: Hexagonal (Ports & Adapters) + Lightweight CQRS modular monolith, PostgreSQL, and an OpenAPI-first HTTP API.**

[![CI](https://github.com/rodanr/go-backend/actions/workflows/ci.yml/badge.svg)](https://github.com/rodanr/go-backend/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![OpenAPI 3.1](https://img.shields.io/badge/OpenAPI-3.1-6BA539.svg)](api/openapi.yaml)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-Only%20Dependency-336791.svg)](compose.yaml)

[Quickstart](#quickstart) · [Architecture](#architecture) · [Use This Template](#use-this-template) · [Documentation](docs/README.md) · [Contributing](CONTRIBUTING.md)

</div>

---

## Why `go-backend`?

Every new backend spends its first weeks re-solving the same plumbing: folder layout, database transactions, background jobs, authentication, observability, and guardrails. `go-backend` answers those decisions once—with working code, ADRs, and automated architecture tests—so you start on your first business feature instead of your tenth architecture meeting.

- **One binary, one dependency.** Deploys as a single Go binary (or split into `api` and `worker` roles via `APP_ROLE`) with PostgreSQL as the only required infrastructure.
- **Business logic first.** Every feature follows a strict **Hexagonal (Ports & Adapters) + Lightweight CQRS** layout under `internal/features/`. Domain aggregates stay pure; infrastructure is swappable under `internal/infra/`.
- **Enforced, not suggested.** [`internal/archtest`](internal/archtest/rules.go) fails the build—with a fix hint—whenever an import crosses a layer boundary, leaks a database driver into `internal/platform/`, or mutates an aggregate outside `domain/`.
- **Built for humans and AI coding agents.** Predictable structure, [`AGENTS.md`](AGENTS.md), and `.claude/` rules, hooks, and skills keep contributions consistent.

## What's Included

| Area | Built-in Foundation |
| --- | --- |
| **Architecture** | Hexagonal Ports & Adapters + Lightweight CQRS (`domain/`, `app/`, `app/{command,query}/`, `adapters/{httpapi,postgres,worker}/`, `events/`) enforced by `archtest` |
| **Tech-Agnostic Core** | 100% driver-free `internal/platform/` (`tx`, `cqrs`, `httpx`, `events`, `jobs`, `resilience`, `telemetry`, `idempotency`) with swappable adapters in `internal/infra/{postgres,river,smtp,otel}` |
| **Contract-First API & SQL** | OpenAPI 3.1 spec (`api/`) → `oapi-codegen` strict server & typed client + request validation; `sqlc` typed queries + 5 clean baseline Goose migrations |
| **Distributed Systems** | Transactional outbox & River background jobs, `Idempotency-Key` middleware with crash-recovery leases, circuit-breaker-protected outbound delivery, and redacted DLQ inspection/replay (`app admin jobs`) |
| **Observability** | OpenTelemetry HTTP/app tracing with `trace_id`/`span_id` log correlation (`slog`), Prometheus metrics on a dedicated listener, and `/livez` + `/readyz` probes |
| **First-Party Auth** | Invite-only sign-up, argon2id hashing, rotating refresh tokens with reuse detection, per-session revocation, password recovery, GDPR account deletion, and an append-only audit log |
| **Email & Webhooks** | Queued SMTP delivery (Mailpit locally, in-memory fake in tests) and a generic signature-verified, deduplicated webhook receiver |
| **Quality & Security** | `golangci-lint`, fuzz targets for untrusted-input parsers, `govulncheck`, `squawk` migration safety, `docscheck`, CI workflows, and Lefthook Git hooks |
| **Scaffolding & Reference** | `notes` reference feature, `make feature` scaffolder (verified in CI against `notes`), and `make rename` template renamer |

Anything not every project needs (OAuth, multi-tenancy, CORS, MFA, browser cookies) is documented as a step-by-step recipe in [`docs/extending.md`](docs/extending.md) rather than dead code you have to carry.

> [!IMPORTANT]
> Have the authentication flow reviewed independently before launching to production users. See [`docs/security.md`](docs/security.md) and [`docs/production-checklist.md`](docs/production-checklist.md).

## Quickstart

**Prerequisites:** Go, Docker with Compose v2, `jq`, and Node.js (for OpenAPI tooling). Tool and runtime versions are pinned in [`go.mod`](go.mod), [`compose.yaml`](compose.yaml), and [`tools.mod`](tools.mod).

```sh
make setup     # install pinned dev tools and Git hooks, create .env
make up        # start Postgres and Mailpit (local dev inbox on :8025)
make migrate   # apply the 5 baseline database migrations
make dev       # run the API + worker with hot reload on :8080

curl http://localhost:8080/readyz   # → ok
```

<details>
<summary>Create your first account & explore admin CLI commands</summary>

Sign-up is invite-only by default. Create a user or invitation from the CLI:

```sh
go run ./cmd/app admin create-user you@example.com   # reads password from stdin
go run ./cmd/app admin invite friend@example.com     # prints a single-use invite code
```

Inspect or replay discarded background jobs (DLQ, args redacted):

```sh
go run ./cmd/app admin jobs stats
go run ./cmd/app admin jobs list-failed
go run ./cmd/app admin jobs retry <job-id>
```

</details>

Run `make doctor` to verify your local environment, or `make help` to list every target.

## Architecture

Every business feature lives under `internal/features/<name>/` and follows one strict inward-pointing dependency graph ([ADR 0023](docs/decisions/0023-tech-agnostic-platform-and-infra-separation.md), [ADR 0025](docs/decisions/0025-application-facade-and-colocated-cqrs.md)):

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, idempotency, errors"]
    httpx --> http["adapters/httpapi<br/>HTTP in, HTTP out"]
    http --> app["app/app.go<br/>Application{Commands, Queries}"]
    app --> cmd["app/command<br/>write use cases & write interfaces"]
    app --> qry["app/query<br/>read use cases, DTOs & read interfaces"]
    cmd --> domain["domain<br/>pure aggregates & rules"]
    cmd -. write interface .-> pg["adapters/postgres<br/>SQL & transactional outbox"]
    qry -. read interface .-> pg
    pg --> db[(Postgres)]
    pg -- "same transaction" --> river[(infra/river = outbox)]
    river --> worker["adapters/worker<br/>jobs & event subscribers"]
    worker --> app
```

### Where do I write what?

| I want to... | Write it in |
| --- | --- |
| Change the HTTP contract | `api/*.yaml`, then run `make gen` |
| Add a business rule or invariant | `internal/features/<m>/domain/<entity>.go` (encapsulated aggregate method) |
| Add a write or read use case (and its consumer interface) | `internal/features/<m>/app/command/` or `internal/features/<m>/app/query/` (exposed via `app/app.go`) |
| Change SQL, locking, or queries | `internal/features/<m>/adapters/postgres/` and its `.sql` file |
| Map HTTP/JSON to commands or queries | `internal/features/<m>/adapters/httpapi/` |
| Handle background jobs or domain events | Command in `app/command/`, registered in `adapters/worker/` |
| Swap or add infrastructure / third-party adapter | Contract in `internal/platform/` or `app/`, adapter in `internal/infra/<tech>/` |

<details>
<summary>Project directory layout</summary>

```text
api/                    OpenAPI 3.1 contract (openapi.yaml, paths/, schemas/) and codegen config
cmd/app/                Entrypoint: serve | migrate | healthcheck | version | admin
db/                     5 baseline migrations (Goose), schema.sql snapshot, init-roles.sql
internal/
  features/<m>/         Isolated business features (notes, identity, ...)
    domain/             Pure aggregates, value objects, errors, domain events
    app/                Application{Commands, Queries} facade (app.go)
      command/          Write use cases, command structs & consumer-side write interfaces
      query/            Read use cases, query structs, view DTOs & read interfaces
    adapters/httpapi/   Inbound HTTP handlers (only importer of internal/gen/api)
    adapters/postgres/  Outbound Postgres repository (only importer of internal/gen/db/<m>)
    adapters/worker/    Inbound job workers and event subscribers
    events/             Public, versioned event contracts (only cross-feature import)
  platform/             100% tech-agnostic contracts & plumbing (zero pgx/river/smtp/otel-sdk)
  infra/                Swappable infrastructure adapters (postgres/, river/, smtp/, otel/)
  bootstrap/            Composition root (one wire_<feature>.go per feature)
  gen/                  Generated API & sqlc code (never edited by hand)
  archtest/             Automated architecture boundary tests
  testutil/             Isolated, migrated Postgres test helpers
tools/                  rename, newfeature scaffolder, docscheck, migrateroundtrip
docs/                   Architecture guides, security guarantees, extending recipes, ADRs
.claude/                Layer rules, hooks, skills, and review agents
```

</details>

## Use This Template

1. Click **Use this template** on GitHub (or clone this repo).
2. Rename the binary, module path, and references in one command:

```sh
make rename name=acme-api module=github.com/acme/acme-api          # preview
make rename name=acme-api module=github.com/acme/acme-api apply=1  # apply
```

3. Scaffold your first feature with the full Hexagonal + CQRS layout, OpenAPI spec, migration, and tests:

```sh
make feature name=projects singular=project          # preview
make feature name=projects singular=project apply=1  # write files
```

4. Keep or remove the `notes` example feature, then run `make check` to verify everything end-to-end.

## Common Commands

| Command | Description |
| --- | --- |
| `make test-unit` | Fast Docker-free loop: architecture rules, domain, and app unit tests |
| `make test` | Full test suite against real Postgres with `-race` and `-shuffle=on` |
| `make check` | Everything CI runs: format, vet, lint, tests, `govulncheck`, tidy, docs links |
| `make gen` / `make gen-check` | Regenerate OpenAPI + sqlc code / verify generated code is up to date |
| `make db-check` / `make db-update` | Verify migration roundtrip, `sqlc vet`, `squawk`, and `db/schema.sql` |
| `make feature name=x singular=y` | Scaffold a new feature (add `apply=1` to write) |
| `make migration name=add_x` | Create a new forward-only Goose migration |
| `make fuzz` | Fuzz parsers of untrusted input (`FUZZTIME`, `FUZZ_CPUS`) |
| `make build` / `make image` | Build the binary / minimal non-root container image |

## Documentation

New to the codebase? Start with [`docs/README.md`](docs/README.md) for a guided reading order:

- **[Request Walkthrough](docs/request-walkthrough.md)** — trace one request from OpenAPI spec to Postgres, file by file.
- **[Architecture Guide](docs/architecture.md)** — feature shape, cross-feature communication, and write-path guarantees.
- **[Adding a Feature](docs/adding-a-feature.md)** — step-by-step guide to creating a new feature.
- **[Security Guarantees](docs/security.md)** — every security guarantee mapped directly to its regression test.
- **[Extending the Template](docs/extending.md)** — recipes for OAuth, multi-tenancy, CORS, MFA, and more.
- **[Architecture Decision Records](docs/decisions/README.md)** — why every major decision was made.

## Contributing & Security

- Contributions are welcome! Please read **[CONTRIBUTING.md](CONTRIBUTING.md)** before opening a pull request.
- Found a security vulnerability? Please report it privately following **[SECURITY.md](SECURITY.md)**.

## License

Licensed under the **[MIT License](LICENSE)**. Every dependency and build tool used by this template is free and open source.
