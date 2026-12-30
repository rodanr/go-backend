# AGENTS.md

## What this repo is

A production-grade Go backend template: one binary (a modular monolith), PostgreSQL as the only required service, and an OpenAPI-first HTTP API. Versions are pinned in `go.mod`, `compose.yaml` and `tools.mod`; do not repeat them in prose. Features follow one fixed shape, and tests enforce it.

Read `docs/architecture.md` for the why and `docs/glossary.md` for unfamiliar terms.
Per-layer rules load automatically from `.claude/rules/` when you touch matching files. Skills in `.claude/skills/` cover recurring tasks (`/add-feature`, `/add-endpoint`, `/connect-features`).

## Commands

| Command | Use |
| --- | --- |
| `make test-unit` | Fast loop, no Docker: architecture rules and all non-database tests. Run this constantly. |
| `make test` | Full suite with real Postgres (needs Docker). A skipped DB test is a failure here. |
| `make check` | fmt, vet, lint, tests, vulncheck, tidy, docs links. Run before claiming work is done. |
| `make docs-check` | Docs, rules and skills point at paths, links and make targets that exist. |
| `make lint` / `make fmt` | golangci-lint / formatters. |
| `make fuzz` | Fuzz the parsers of untrusted input (`FUZZTIME=10s` and `FUZZ_CPUS=2` by default); every `Fuzz` test must be listed in `scripts/fuzz.sh`. |
| `make migration name=x` | New forward-only migration. |
| `make up` / `make migrate` / `make dev` | Local Postgres + Mailpit / apply migrations / run with hot reload. |
| `make feature name=projects singular=project` | Scaffold a new feature (preview; add `apply=1` to write). |
| `make rename name=… module=…` | Rename the template into a new project. |

## Golden rules

1. **Spec first.** Change `api/` or `*.sql`, then regenerate (`make gen`), then fix the compile errors. Never edit `internal/gen/**` (a hook blocks it).
2. **One Hexagonal + CQRS feature shape:** every feature lives under `internal/features/<m>` with `domain/` (encapsulated aggregates, value objects, errors, domain events; pure), `app/` (`app.go` facade: `Application{Commands, Queries}`), `app/command/` (write use cases colocating command structs, handler contracts, and consumer-side write interfaces), `app/query/` (read use cases colocating query structs, view DTOs, and read interfaces), `adapters/postgres/` (outbound DB adapter; never imports `app/` or `app/command/`), `adapters/httpapi/` (inbound HTTP adapter; calls `app.Application`), `adapters/worker/` (optional inbound async adapter; calls `app.Commands`), and `events/` (public event contract). Dependencies point inward; `internal/archtest` fails the build on a wrong import and says how to fix it (ADR 0025).
3. **Transactions & outbox go through `platform/tx.Manager.WithinTx`** so locking, saving, event publishing (`events.Publisher`), and transactional mail (`mail.Enqueuer.SendTx`) commit or roll back together; outbox and transactional mail fail closed outside `WithinTx` (ADR 0023).
4. **Side effects (email, third-party calls) are jobs or events, never inline** and never inside a transaction closure. Job args are ids only (exceptions: event envelopes, queued email; ADR 0009). Event subscribers and job workers must be idempotent.
5. **Business rules live in encapsulated entity methods**, not in `adapters/httpapi`, SQL or use cases. Use cases orchestrate; they do not decide.
6. **Errors:** return `*errs.Error` kinds from entities and use cases; only `platform/httpx` maps them to HTTP. Wrap once with context (`fmt.Errorf("load note: %w", err)`); log or return, never both.
7. **Hexagonal testing pyramid:** pure `domain/` unit tests + fast Docker-free `app/command` & `app/query` tests (narrow in-memory fakes allowed) + real Postgres (`testutil.NewDB`) adapter tests + full-stack `internal/bootstrap` E2E tests (ADR 0022).
8. **Migrations are immutable once merged.** Add a new one. Follow `.claude/rules/migrations.md`.
9. **Defaults fail closed.** A default must never weaken a safeguard: a setting every safeguard depends on has no default (`APP_ENV`), and production-only checks refuse a configuration instead of falling back. Read `.claude/rules/security.md` before touching the HTTP edge, configuration, auth, mail, webhooks or the database roles.
10. **A guarantee is a test.** Anything the docs promise (`docs/security.md` lists each with a bracketed `tests:` list) has a test that fails without it, and `make docs-check` checks the names. A defect gets a regression test that failed first, run through the production composition (`internal/bootstrap`), not only the unit alone. A disputed finding is settled by a failing test, not by argument.
11. **Untrusted input is bounded before it is worked on:** size and rate limits come before hashing, token lookups or buffering; parsers of anything a client sends get a `Fuzz` target (`make fuzz`); error responses never echo input or internals.

## Go rules

- Packages: short, lowercase, no `util`/`common`/`helpers`/`models`; no stutter (`domain.Note`, not `domain.NoteModel`; `command.Create`, not `command.CreateCommand`; `query.Get`, `query.NoteView`; ADR 0025).
- `internal/platform` stays small, feature-free, and **100% technology-agnostic** (zero `pgx`, `river`, `smtp`, or `otel/sdk` imports); swappable infrastructure adapters live in `internal/infra/` (ADR 0023).
- Interfaces live next to their consumer in `app/command/` or `app/query/` (for features) or `internal/platform/` (for shared infra capabilities), and are small and segregated. Accept interfaces, return concrete types.
- `ctx` is the first parameter and is never stored in a struct.
- Time comes from `clock.Clock`; IDs from `ids.New()`; logging is `log/slog` with `*Context` methods and snake_case keys. Never log secrets.
- No globals, no `init()`, no goroutines outside `internal/platform`, no DI framework.
- No `time.Sleep` (the linter forbids it): wait for a condition (`testutil.Eventually`, a channel, a context).
- Early returns; keep the happy path unindented. Doc comments on exports explain why, not what.
- A little duplication beats a premature abstraction.

## Extensions

Before adding infrastructure the template does not ship (tracing, metrics, CORS, idempotency keys, OAuth, MFA, tenancy, third-party APIs, webhooks), follow its recipe in `docs/extending.md` instead of inventing an approach.
Add one extension at a time, with tests; record an ADR when it changes a decision (ADR 0008). If no recipe exists, write one there as part of the change.

## Definition of done

`make check` passes with real output pasted into your report (never "should pass"); new behaviour has tests that failed first; docs and ADRs updated when a decision changed, with `make docs-check` green.

## Commits

Conventional Commits: `type(scope): subject`, imperative, 72 characters or fewer; scope is the feature or area. **Never add AI attribution** (no `Co-Authored-By`, no "Generated with"): a git hook and CI reject it.
If you deviate from an ADR in `docs/decisions/`, add a superseding ADR in the same change.

## Gotchas

- `SKIP` is not pass. If Docker is down, say so; do not report green.
- `go test ./...` without `REQUIRE_DOCKER=1` silently skips database tests; use `make test`.
- Runtime role `app` cannot create tables; test DDL goes through `testutil.OwnerExec`.
