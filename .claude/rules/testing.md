---
paths:
  - "**/*_test.go"
---

# Testing rules

- Table-driven tests with `t.Parallel()` (subtests too). Name cases by behaviour ("not found when owned by someone else").
- Entity tests (`internal/<m>/domain/<entity>_test.go`, package `domain_test`) are pure and need no Docker. Use case tests (`internal/<m>/service`, package `service_test`) and `postgres` tests (`internal/<m>/postgres`) use `testutil.NewDB(t)` (fresh migrated database per test, runtime role) and the real `postgres.New`. Test DDL goes through `testutil.OwnerExec`.
- No mocks or fakes of our own code, including a feature's `Repository` interface (the architecture test fails on one). Third-party boundaries get fakes: `integrations/<p>/fake.go`, and `testutil.EventRecorder` for the outbox.
- End-to-end tests live in `internal/bootstrap/e2e_test.go` and call the API through the generated client; every response is validated against the spec.
- Write the failing test first, watch it fail for the right reason, then implement.
- Never skip a test to get green. `SKIP` is not pass: `make test` sets `REQUIRE_DOCKER=1` so a skipped database test fails.
- Assert on behaviour and error codes (`errs.Is(err, code)`), not message text.
- Race-sensitive code needs a test that holds a lock deterministically, not a sleep.
