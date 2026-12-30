# Testing

| Loop | Command | Needs Docker | Use |
| --- | --- | --- | --- |
| Fast | `make test-unit` | no | Architecture rules, pure entity and platform tests; DB tests are skipped with `-short` |
| Full | `make test` | yes | Everything with real Postgres and the race detector; a skipped DB test **fails** (`REQUIRE_DOCKER=1`) |
| CI | `make check` | yes | Format, vet, lint, full tests, vulnerability scan, tidy |

## Database tests

`testutil.NewDB(t)` returns a pool on a fresh, fully migrated database connected as the **runtime role**, so missing grants fail tests, not production. One migrated template database exists per set of migration files (named by a hash); each test clones it with `CREATE DATABASE … TEMPLATE … STRATEGY FILE_COPY` and drops the clone afterwards. The server comes from `TEST_DATABASE_URL` (a superuser URL; CI uses a service container) or a postgres:18 testcontainer. Use `testutil.OwnerExec` for test-only DDL.

## Principles

- Test behaviour, not implementation; assert on error codes, not messages.
- **Hexagonal testing pyramid (ADR 0025):** pure `domain/` unit tests and fast Docker-free `app/{command,query}/` tests using narrow in-memory fakes of consumer-side interfaces; real-Postgres adapter tests in `adapters/postgres/` via `testutil.NewDB(t)`; full-stack E2E tests in `internal/bootstrap/`. Third-party fakes live in `internal/infra/<tech>/fake.go`, and `testutil.EventRecorder` fakes the outbox. Reflection mocking libraries are banned by `depguard`.
- Table-driven with `t.Parallel()`. Tests for concurrency hold a lock deterministically instead of sleeping; waiting for something asynchronous uses `testutil.Eventually` (a condition, never a guess). `time.Sleep` is forbidden by the linter.
- Write the failing test first, and keep it: every defect found by a review or in production gets a regression test that fails without the fix.
- Parsers of untrusted input (anything read from a request, a header, a cursor, a stored hash) have a `Fuzz` target next to their tests and a line in `scripts/fuzz.sh`; `make fuzz` runs them and CI runs them weekly. A failure found by the fuzzer lives on as a corpus file under `testdata/fuzz`.
- Test the real chain. Middleware that reads `r.Pattern`, the context or the body behaves differently behind a nested mux or after another middleware copied the request: test it through the same composition production uses (`internal/bootstrap`), not only alone.
- The suite runs in random order (`-shuffle=on`) so hidden order dependence fails early.
- A guarantee written in `docs/security.md` ends with a bracketed `tests:` list naming the tests that prove it; `make docs-check` fails when a named test does not exist.

## Agent mistakes and the check that catches each

| Mistake | Caught by |
| --- | --- |
| Editing generated code | Claude hook, deny rule, CI `gen-check` |
| Spec/SQL changed without regenerating | Stop hook nudge, CI `gen-check` |
| Editing a committed migration | Claude hook; CI `migrations` job (`scripts/check-migrations-immutable.sh`) |
| Wrong layer import, cross-feature import, `go` statement in business code, implementations inside `ports/`, exported fields on domain aggregates, struct literals or overwrites of aggregates outside `domain` | `internal/archtest` |
| `time.Now`, `http.DefaultClient`, `fmt.Print` in business code; `time.Sleep` anywhere | golangci `forbidigo` |
| A fuzz target nobody runs; a domain package importing `os`, `database/sql` or `net`; a pointer taken to a protected entity field | `internal/archtest` |
| A guarantee in `docs/security.md` whose test was renamed or never written | `make docs-check` (the bracketed `tests:` list) |
| A defect class seen before (weakening defaults, spoofable client ids, unbounded input, lock-order inversions, swallowed job errors, ambiguous signed messages) | `.claude/rules/security.md`, the `security-reviewer` agent and the `/review` skill |
| Dependencies with a new advisory, a secret in history, a parser a fresh fuzz run breaks | the weekly `scheduled` workflow |
| `pgtype` leaking out of `adapters/postgres/mapping.go`; `pgx`/`river` outside `adapters/postgres` and `internal/infra`; mocks; zap/logrus | golangci `depguard` |
| Skipped DB tests reported as passing | `REQUIRE_DOCKER=1` in `make test` and CI |
| Secrets in commits | lefthook + CI Betterleaks |
| AI attribution or non-conventional commit | `commit-msg` hook + CI `commits` job |
