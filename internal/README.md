# internal

Everything the program is made of. Two kinds of folders live here, and the difference matters:

## Business features (what the product does)

| Folder | What it is |
| --- | --- |
| `notes/` | The reference feature: personal notes. Copy its shape for a new feature (`make feature`). |
| `identity/` | Accounts, sessions, tokens, email verification, password recovery. |

Each feature has the same sub-packages: `domain/` (the rules), `service/` (the use cases), `postgres/` (storage), `httpapi/` (HTTP), `events/` (public event contract) and optionally `worker/`. Read its own `README.md` first. Features never import each other, only a feature's `events` ([docs/architecture.md](../docs/architecture.md#features-working-together)).

## Infrastructure (how the program runs; no business rules)

| Folder | What it is |
| --- | --- |
| `platform/` | Shared technical packages: config, database helpers, HTTP middleware, errors, jobs, logging, ids, the clock. Never imports a feature. |
| `integrations/` | Adapters for third parties (for example SMTP), behind interfaces that features declare. |
| `bootstrap/` | The composition root: builds every feature and plugs them together. Only `cmd/` imports it. |
| `gen/` | Generated code (OpenAPI interface and client, typed SQL). Never edited by hand; run `make gen`. |
| `archtest/` | Tests that enforce the architecture rules. |
| `testutil/` | Test helpers: a fresh, migrated Postgres database per test. |
