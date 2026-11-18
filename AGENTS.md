# AGENTS.md

API-only Go server template: modular monolith, Postgres 18, spec-first. Read `docs/architecture.md` for the why.
Per-layer rules load automatically from `.claude/rules/` when you touch matching files.

## Commands

| Command | Use |
| --- | --- |
| `make test-unit` | Fast loop, no Docker: architecture rules and all non-database tests. Run this constantly. |
| `make test` | Full suite with real Postgres (needs Docker). A skipped DB test is a failure here. |
| `make check` | fmt, vet, lint, tests, vulncheck, tidy. Run before claiming work is done. |
| `make lint` / `make fmt` | golangci-lint / formatters. |
| `make migration name=x` | New forward-only migration. |
| `make up` / `make migrate` / `make dev` | Local Postgres + Mailpit / apply migrations / run with hot reload. |
| `make module name=projects singular=project` | Scaffold a new module (preview; add `apply=1` to write). |
| `make rename name=… module=…` | Rename the template into a new project. |

## Golden rules

1. **Spec first.** Change `api/` or `*.sql`, then regenerate (`make gen`), then fix the compile errors. Never edit `internal/gen/**` (a hook blocks it).
2. **One module shape:** `internal/<m>` (domain), `<m>/events`, `<m>/app`, `<m>/postgres`, `<m>/httpapi`. Dependencies point inward; `internal/archtest` fails the build on a wrong import and says how to fix it.
3. **Writes go through `Store.Update` / `Store.Create`** so locking, saving and event publishing cannot be forgotten. `pg.InTx` only when one transaction spans several aggregates.
4. **Side effects (email, third-party calls) are jobs or events, never inline** and never inside a transaction closure. Job args are ids only (exceptions: event envelopes, queued email; ADR 0009). Event subscribers and job workers must be idempotent.
5. **Business rules live in domain methods**, not in handlers, SQL or `app`. `app` orchestrates; it does not decide.
6. **Errors:** return `*errs.Error` kinds from domain/app; only `platform/httpx` maps them to HTTP. Wrap once with context (`fmt.Errorf("load note: %w", err)`); log or return, never both.
7. **No mocks of our own code.** Test against real Postgres (`testutil.NewDB`); fakes only for third parties.
8. **Migrations are immutable once merged.** Add a new one. Follow `.claude/rules/migrations.md`.

## Go rules

- Packages: short, lowercase, no `util`/`common`/`helpers`/`models`; no stutter (`notes.Note`, not `notes.NoteModel`).
- Interfaces belong to the consumer, are small, and exist only for third parties or cross-module reads. Accept interfaces, return concrete types.
- `ctx` is the first parameter and is never stored in a struct.
- Time comes from `clock.Clock`; IDs from `ids.New()`; logging is `log/slog` with `*Context` methods and snake_case keys. Never log secrets.
- No globals, no `init()`, no goroutines outside `internal/platform`, no DI framework.
- Early returns; keep the happy path unindented. Doc comments on exports explain why, not what.
- A little duplication beats a premature abstraction.

## Definition of done

`make check` passes with real output pasted into your report (never "should pass"); new behaviour has tests that failed first; docs and ADRs updated when a decision changed.

## Commits

Conventional Commits: `type(scope): subject`, imperative, 72 characters or fewer; scope is the module or area. **Never add AI attribution** (no `Co-Authored-By`, no "Generated with"): a git hook and CI reject it.
If you deviate from an ADR in `docs/decisions/`, add a superseding ADR in the same change.

## Gotchas

- `SKIP` is not pass. If Docker is down, say so; do not report green.
- `go test ./...` without `REQUIRE_DOCKER=1` silently skips database tests; use `make test`.
- Runtime role `app` cannot create tables; test DDL goes through `testutil.OwnerExec`.
