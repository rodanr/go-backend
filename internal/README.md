# internal

Everything the program is made of. Business features and shared infrastructure are kept strictly separate (ADR 0023, ADR 0025):

## Business features (`internal/features/`)

| Folder | What it is |
| --- | --- |
| `features/notes/` | The reference feature: personal notes. Copy its shape for a new feature (`make feature`). |
| `features/identity/` | Accounts, sessions, tokens, email verification, password recovery, audit log. |

Each feature has the same Hexagonal + CQRS sub-packages: `domain/` (encapsulated aggregates & rules), `app/` (`Application{Commands, Queries}` facade), `app/command/` (write use cases & consumer-side write interfaces), `app/query/` (read use cases, view DTOs & read interfaces), `adapters/postgres/` (storage), `adapters/httpapi/` (HTTP), `events/` (public event contract) and optionally `adapters/worker/` (jobs & subscribers). Read its own `README.md` first. Features never import each other, only a feature's `events` ([docs/architecture.md](../docs/architecture.md#features-working-together)).

## Shared platform, infrastructure & tooling (no business rules)

| Folder | What it is |
| --- | --- |
| `platform/` | 100% technology-agnostic contracts and plumbing: `tx`, `cqrs`, `httpx`, `events`, `jobs`, `mail`, `resilience`, `telemetry`, `idempotency`, `config`, `errs`, `ids`, `clock`. Never imports a feature, `infra/`, `pgx`, or `river`. |
| `infra/` | Concrete swappable infrastructure adapters (`postgres/`, `river/`, `smtp/`, `otel/`) implementing `platform/` ports. |
| `bootstrap/` | The composition root: builds every feature and plugs them together. Only `cmd/` imports it. |
| `gen/` | Generated code (OpenAPI interface and client, typed SQL). Never edited by hand; run `make gen`. |
| `archtest/` | Tests that enforce the architecture rules and aggregate encapsulation. |
| `testutil/` | Test helpers: a fresh, migrated Postgres database per test and event recorder. |
