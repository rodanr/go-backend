---
paths:
  - "internal/*/worker/**"
---

# Worker package rules (`internal/<m>/worker`)

The background entry point of a feature, next to `handler` (HTTP): a job or an event triggers a use case. Optional: only features with background work have one.

- Registers job workers (`jobs.Register`, `jobs.RegisterPeriodic`) and event subscribers (`events.Subscribe`) and calls `<m>/service` use cases. No business rules, no SQL: if you write an `if` about business meaning, move it to the entity or the service.
- One entry point, `worker.Register(jobReg, evReg, svc)`, called from `internal/bootstrap/wire_<m>.go`.
- Imports: own `service`, `domain` and `events`, `platform/*` except `pg` and `httpx`, and other features' `events`. Never `net/http`, generated code, `integrations/*`, `bootstrap`, your own `repository` or `handler`, or another feature. The service, repository and handler never import `worker`. The architecture test fails otherwise.
- Job `Args`: define them here when only the worker starts the job (`CleanupArgs`); keep them in `service` when a use case enqueues the job itself (`PasswordResetArgs`), because the service must not import `worker`. Args hold ids only (ADR 0009) with a stable `Kind()`.
- Workers and subscribers must be idempotent (delivery is at least once). Never change job kinds, subscriber names or event names: queued rows depend on them.
- No goroutines. A worker that does I/O does it through a service use case.
