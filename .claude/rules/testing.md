---
paths:
  - "**/*_test.go"
---

# Testing rules

- Table-driven tests with `t.Parallel()` (subtests too). Name cases by behaviour ("not found when owned by someone else").
- Domain tests are pure and need no Docker. App and Store tests use `testutil.NewDB(t)` (fresh migrated database per test, runtime role). Test DDL goes through `testutil.OwnerExec`.
- No mocks of our own code. Third parties get a hand-written fake in `integrations/<p>/fake.go`.
- End-to-end tests live in `internal/bootstrap/e2e_test.go` and call the API through the generated client; every response is validated against the spec.
- Write the failing test first, watch it fail for the right reason, then implement.
- Never skip a test to get green. `SKIP` is not pass: `make test` sets `REQUIRE_DOCKER=1` so a skipped database test fails.
- Assert on behaviour and error codes (`errs.Is(err, code)`), not message text.
- Race-sensitive code needs a test that holds a lock deterministically, not a sleep.
