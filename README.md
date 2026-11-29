<div align="center">

# go-backend

**A well-organised starting point for Go backends that serve a JSON API.**

Go · Postgres 18 · OpenAPI-first · jobs, email and sign-in included

</div>

---

## Why this exists

Starting a backend usually means choosing a folder structure, wiring a database and agreeing on conventions. This template makes those decisions up front, so you can begin with your first feature.

It is also built for working with AI coding agents. The rules are written down, and tests fail with a helpful message when someone (a person or an agent) puts code in the wrong place.

## What you get

- **Sign-in that works out of the box.** Sign up (invite-only by default), sign in, rotating refresh tokens, a list of your sessions you can end one by one, password recovery, account deletion that erases personal data, and an audit log.
- **A contract you can trust.** Describe your API in OpenAPI first; the server code and the SQL layer are generated from it, and requests are checked against it.
- **Background work that cannot get lost.** Jobs and events run on Postgres, so a change and its follow-up work are saved together or not at all.
- **Email and webhooks.** Queued email (SMTP, with a fake for tests and Mailpit for local dev) and a generic webhook receiver.
- **Guard rails.** Architecture tests that stop wrong imports, plus lint, fuzzing of the input parsers, vulnerability scanning (weekly too), CI and Git hooks.
- **Something to watch in production.** Prometheus metrics on a listener of their own: request rate, errors and latency per route, the database pool, and the job queue (how much is waiting, how old, how much failed for good).
- **Tooling for growth.** A scaffolder for new features, a rename tool, a small Docker image and ready-made Claude Code skills and review agents.
- **A worked example.** The `notes` feature shows every convention in one small place.

Only Postgres is required to run it. Anything not every project needs (tracing, OAuth, multi-tenancy and so on) is a step-by-step recipe in [`docs/extending.md`](docs/extending.md), not code you have to carry.

> Before real users arrive, have the sign-in code reviewed by someone outside the project. See [`docs/security.md`](docs/security.md).

## Quickstart

You need Go (the version is in `go.mod`), Docker with Compose v2, `jq` and Node.js (used for OpenAPI tooling).

```sh
make setup     # install the pinned tools and Git hooks, create .env
make up        # start Postgres 18 and Mailpit (a local inbox for dev email)
make migrate   # create the database tables
make dev       # run the server with hot reload on :8080

curl localhost:8080/readyz   # should answer OK
```

<details>
<summary>Create your first account</summary>

Sign-up is invite-only by default, so make the first user from the command line:

```sh
go run ./cmd/app admin create-user you@example.com   # reads the password from stdin
# or hand someone an invitation code:
go run ./cmd/app admin invite friend@example.com
```

</details>

Something not working? `make doctor` checks your setup, and `make help` lists every command.

## How a request flows

Every feature has the same simple shape, so you always know where things live:

```mermaid
flowchart LR
    Client --> http["httpapi<br/>HTTP in, HTTP out"]
    http --> usecase["use case<br/>the steps, in service/"]
    usecase --> entity["entity<br/>the business rules"]
    usecase --> store["postgres<br/>SQL"]
    store --> pg[(Postgres)]
    store -. "saved together" .-> jobs["jobs and events"]
```

### Where do I write what?

| I want to... | Write it in |
| --- | --- |
| change the API contract | `api/*.yaml`, then `make gen` |
| add a business rule | the entity: a method in `internal/<m>/domain/<entity>.go` |
| add a use case (a sequence of steps) | `internal/<m>/service/<usecase>.go` (one file each) |
| change SQL or how things are saved | `internal/<m>/postgres/` and its `.sql` file |
| map JSON and HTTP to a use case | `internal/<m>/httpapi/` |
| run work from a job or an event | the use case in `<m>`, registered in `<m>/worker` |
| call a third party | a port in `<m>/service/ports.go`, an adapter in `internal/integrations/<p>` |

New here? Read [`docs/README.md`](docs/README.md) for a reading order, then [`docs/request-walkthrough.md`](docs/request-walkthrough.md), which follows one request through the code, file by file.

## Everyday commands

| Command | What it does |
| --- | --- |
| `make test-unit` | Fast checks with no Docker (seconds). Run it all the time. |
| `make test` | The full suite against a real Postgres, with the race detector |
| `make check` | Everything CI runs: format, vet, lint, tests, vulnerability scan, tidy |
| `make gen` / `make gen-check` | Regenerate code from `api/` and SQL / fail if generated code is stale |
| `make feature name=projects singular=project` | Scaffold a new feature (a preview; add `apply=1` to write it) |
| `make migration name=add_x` | Create a new database migration |
| `make db-check` | Prove migrations and queries on a fresh Postgres 18 |
| `make fuzz` | Fuzz the parsers of untrusted input (gentle by default: `FUZZTIME`, `FUZZ_CPUS`) |
| `make build` / `make image` | Build the binary / a small container image (about 23 MB, non-root) |

## What is where

<details>
<summary>Project layout</summary>

```
api/                 the OpenAPI contract and its tooling config
cmd/app/             the program: serve | migrate | healthcheck | version
db/                  everything database: the migrations (SQL, only ever added, never edited), schema.sql, init-roles.sql
internal/<feature>/  one folder per feature (notes, identity, ...), with
                     domain/ service/ postgres/ httpapi/ events/ and an optional worker/
internal/platform/   shared plumbing (config, database, HTTP helpers, errors, health, ...)
internal/bootstrap/  the one place that plugs every feature together
internal/archtest/   tests that enforce the architecture
internal/testutil/   a fresh, migrated Postgres database for each test
tools/rename/        turns this template into your project
tools/newfeature/    scaffolds a new feature from the notes example
docs/                guides, decisions and operations notes
.claude/             rules, hooks and skills for Claude Code
```

</details>

## Start your own project

```sh
make rename name=acme-api module=github.com/acme/acme-api          # preview the changes
make rename name=acme-api module=github.com/acme/acme-api apply=1  # make them
```

Or ask Claude Code to run the `/start-project` skill. It also handles the example feature, fresh Git history and picking extensions. What you can add later is listed in [`docs/extending.md`](docs/extending.md).

## Principles

- **Start small.** The template ships only what every project needs. Everything else is a documented recipe.
- **Free tools only.** You never need a paid service to build, test or run it.
- **Automated guard rails.** Import rules, lint, hooks and CI catch mistakes early, and the messages say how to fix them.
- **Write decisions down.** [`docs/decisions/`](docs/decisions/README.md) explains why things are the way they are. To change one, add a new decision.

## Licence

This template is proprietary, all rights reserved, and not published. The tools it is built on are all free and open source.
