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
- No mocks or fakes of our own code, including a feature's `Repository` interface (the architecture test fails on one). Real Postgres for `postgres/` and use cases; a use case that needs another feature is tested with that feature's real `Service` over the same database; fakes only for third-party boundaries (`integrations/<p>/fake.go`, `testutil.EventRecorder` for the outbox).
- Table-driven with `t.Parallel()`. Tests for concurrency hold a lock deterministically instead of sleeping.
- Write the failing test first.

## Agent mistakes and the check that catches each

| Mistake | Caught by |
| --- | --- |
| Editing generated code | Claude hook, deny rule, CI `gen-check` |
| Spec/SQL changed without regenerating | Stop hook nudge, CI `gen-check` |
| Editing a committed migration | Claude hook; CI `migrations` job (`scripts/check-migrations-immutable.sh`) |
| Wrong layer import, cross-feature import, `go` statement in business code, a `Repository` fake, a fake of a port another feature satisfies (wire the real provider instead), entity fields assigned outside `domain` (type-aware: an input struct with the same field name is fine) | `internal/archtest` |
| `time.Now`, `http.DefaultClient`, `fmt.Print` in business code | golangci `forbidigo` |
| `pgtype` leaking out of `postgres/mapping.go`; pgx in a feature's domain or service package; mocks; zap/logrus | golangci `depguard` |
| Skipped DB tests reported as passing | `REQUIRE_DOCKER=1` in `make test` and CI |
| Secrets in commits | lefthook + CI Betterleaks |
| AI attribution or non-conventional commit | `commit-msg` hook + CI `commits` job |
