---
paths:
  - "**/*_test.go"
---

# Testing rules

- Table-driven tests with `t.Parallel()` (subtests too). Name cases by behaviour ("not found when owned by someone else").
- **Hexagonal testing pyramid (ADR 0022):**
  - Pure `domain/` unit tests (`internal/features/<m>/domain/*_test.go`, package `domain_test`, no Docker) test aggregate invariants and value objects.
  - Fast Docker-free `app/command/` and `app/query/` unit tests use narrow in-memory fakes of outbound `ports/` interfaces to verify orchestration and error handling.
  - Real-Postgres adapter tests (`internal/features/<m>/adapters/postgres/*_test.go`) use `testutil.NewDB(t)` (fresh migrated database per test, runtime role) to verify SQL, row locking, constraints, and transactional outbox behavior. Test DDL goes through `testutil.OwnerExec`.
  - End-to-end tests live in `internal/bootstrap/` and call the API through the generated client; every response is validated against the OpenAPI spec.
- Third-party boundaries get fakes in `internal/infra/<tech>/fake.go` and `testutil.EventRecorder` for the outbox; never use reflection-based mocking libraries (`testify/mock`, `gomock`, `uber/mock` are banned by `depguard`).
- Write the failing test first, watch it fail for the right reason, then implement.
- Never skip a test to get green. `SKIP` is not pass: `make test` sets `REQUIRE_DOCKER=1` so a skipped database test fails.
- Assert on behaviour and error codes (`errs.Is(err, code)`), not message text.
- Race-sensitive code needs a test that holds a lock deterministically, not `time.Sleep`.
