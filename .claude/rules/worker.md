---
paths:
  - "internal/features/*/adapters/worker/**"
---

# Worker adapter rules (`internal/features/<m>/adapters/worker`)

The inbound async entry point of a feature, next to `adapters/httpapi` (HTTP): a background job or an integration event triggers an application command handler. Optional: only features with background work have one.

- Registers job workers (`jobs.Register`, `jobs.RegisterPeriodic`) and event subscribers (`events.Subscribe`) and calls `app.Commands`. No business rules, no SQL: if you write an `if` about business meaning, move it to the aggregate in `domain/` or a command handler in `app/command/`.
- One entry point, `worker.Register(...)`, called from `internal/bootstrap/wire_<m>.go`.
- **Imports (enforced by `archtest`):** your own `app/`, `app/command/`, `app/query/`, and `events/`, pure `platform/*` packages (`jobs`, `events`), and other features' `events/`. Never `domain/`, `adapters/postgres/`, `adapters/httpapi/`, `internal/infra/*`, `net/http`, generated code, `bootstrap`, or another feature's non-event packages.
- Job `Args`: define them in `adapters/worker/` when only the worker starts the job (`CleanupArgs`); put them in `app/command/` when a command handler enqueues the job itself (`PasswordResetJobArgs`), because `app/command` must not import `adapters/worker`. Args hold ids only (ADR 0009) with a stable `Kind()`.
- Workers and subscribers must be idempotent (delivery is at least once). Never change job kinds, subscriber names, or event names: queued rows depend on them.
- No goroutines. A worker that does I/O does it through an application command handler.
