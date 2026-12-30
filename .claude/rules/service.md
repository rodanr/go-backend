---
paths:
  - "internal/features/*/app/**"
---

# Application rules (`internal/features/<m>/app` and `app/{command,query}`)

The application layer of a feature sits between inbound adapters (`adapters/httpapi`, `adapters/worker`) and the domain (`domain/`) / outbound adapters (`adapters/postgres`, `internal/infra/*`) — see [ADR 0025](../../docs/decisions/0025-application-facade-and-colocated-cqrs.md).

**Where do I write what?**
- `app/app.go`: thin `Application{Commands, Queries}` facade (and optional `Config` / `DefaultConfig`) grouping every command and query handler contract for the feature.
- `app/command/`: one file per write use case (`create.go`, `login.go`) colocating the command struct, handler contract alias, narrow consumer-side persistence interfaces, and handler implementation. Orchestrates `tx.Manager.WithinTx`, loads/locks aggregates, calls domain methods, saves, and publishes `PullEvents()`. Does not decide business rules.
- `app/query/`: one file per read use case (`get.go`, `list.go`) colocating the query struct, view DTO (`*View`), narrow read-model interface, and handler implementation. Reads directly into DTOs without loading domain aggregates or starting write transactions.

- **Imports (enforced by `archtest`)**:
  - `app/` imports only its own `app/command/`, `app/query/`, and pure `platform/` packages.
  - `app/command/` imports `domain/`, `events/`, and pure `platform/` packages; never `app/`, `app/query/`, `net/http`, SQL, `internal/infra/*`, generated code, or its own `adapters/*`.
  - `app/query/` imports pure `platform/` packages (and `domain/` value types if needed); never `app/`, `app/command/`, write repositories, `net/http`, SQL, `internal/infra/*`, or generated code.
- Third parties and cross-feature reads are declared as small consumer-side interfaces in `app/command/` or `app/query/` and wired in `internal/bootstrap/`.
- Background jobs and event subscribers call `app.Commands` from `adapters/worker/`. Job kinds, subscriber names, and event names never change once deployed.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Unit tests in `app/command/` and `app/query/` run fast without Docker using narrow in-memory fakes; Postgres SQL/locking/outbox behavior is tested in `adapters/postgres/` against `testutil.NewDB(t)`.
