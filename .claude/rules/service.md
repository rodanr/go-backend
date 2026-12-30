---
paths:
  - "internal/features/*/app/**"
  - "internal/features/*/ports/**"
---

# Application & Ports rules (`internal/features/<m>/ports` and `app/{command,query}`)

The application layer of a feature sits between inbound adapters (`adapters/httpapi`, `adapters/worker`) and the domain (`domain/`) / outbound adapters (`adapters/postgres`, `internal/infra/*`) — see [ADR 0022](../../docs/decisions/0022-hexagonal-ports-and-cqrs-feature-layout.md).

**Where do I write what?**
- `ports/`: explicit inbound command/query interfaces and DTOs (`<Verb>Command`, `<Verb>Query`, `<Name>DTO`), plus segregated outbound interfaces (write repo, read store, third-party ports). Zero implementations.
- `app/command/`: one file per write use case (`create.go`, `login.go`). Orchestrates `tx.Manager.WithinTx`, loads/locks aggregates, calls domain methods, saves, and publishes `PullEvents()`. Does not decide business rules.
- `app/query/`: one file per read use case (`get.go`, `list.go`). Reads directly from read ports into DTOs without loading domain aggregates or starting write transactions.

- **Imports (enforced by `archtest`)**:
  - `ports/` imports only `domain/`, `events/`, and pure `platform/` types (zero adapter or `internal/infra/` imports).
  - `app/command/` imports `domain/`, `ports/`, `events/`, and pure `platform/` packages; never `net/http`, SQL, `internal/infra/*`, generated code, or its own `adapters/*`.
  - `app/query/` imports `ports/` and pure `platform/` packages; never `domain/`, write repositories, `net/http`, SQL, `internal/infra/*`, or generated code.
- Third parties and cross-feature reads are declared as small segregated interfaces in `ports/` and wired in `internal/bootstrap/`.
- Background jobs and event subscribers call inbound command/query ports from `adapters/worker/`. Job kinds, subscriber names, and event names never change once deployed.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Unit tests in `app/command/` and `app/query/` run fast without Docker using narrow in-memory fakes; Postgres SQL/locking/outbox behavior is tested in `adapters/postgres/` against `testutil.NewDB(t)`.
