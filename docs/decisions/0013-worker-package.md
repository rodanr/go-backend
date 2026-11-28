# 0013 An optional `worker/` package holds a feature's job workers and event subscribers

- Status: accepted (amended by [0015](0015-business-code-at-feature-root.md): `worker/` stays, it now calls the root `Service`; supersedes the "no worker package yet" alternative recorded in [0012](0012-domain-folder.md))
- Date: 2026-11-19

## Context

After ADR 0012 the identity `service/` still mixed use cases with background plumbing: job `Args` and workers, `RegisterJobs`, `RegisterSubscribers` and the event-subscriber closures. A reader looking for "what can the system do" had to skip files that were really "how a queue or the event bus triggers it". ADR 0012 deferred a `worker/` package until a second feature needed one; the team preferred to settle the shape now.

## Decision

A feature may have an optional `<m>/worker` package, a second inbound adapter next to `handler` (HTTP):

```
handler -> service    HTTP request triggers a use case
worker  -> service    a job or an event triggers a use case
```

- `worker` registers job workers (`jobs.Register`, `jobs.RegisterPeriodic`) and event subscribers (`events.Subscribe`) and calls service use cases. It holds no business rules and no SQL.
- It may import its own `service`, `domain` and `events`, `platform` (including `jobs` and `events`) and other features' `events`. It must not import its own `repository` or `handler`, `platform/pg`, `platform/httpx`, `net/http`, integrations, generated code, `bootstrap` or other features. The service, repository and handler must not import `worker`.
- What a job or subscriber does is a service method: `Cleanup`, `RecordAudit`, `HandlePasswordReset`. The `Args` type of a job that a use case itself enqueues (`PasswordResetArgs`) stays in `service`, because the service must not import `worker`; a job only the worker starts (`CleanupArgs`) lives in `worker`.
- The package exposes one entry point, `worker.Register(jobReg, evReg, svc)`, called from `bootstrap/wire_<m>.go`.
- `worker` is optional. `notes` has none, and the scaffolder does not generate one.
- Job kinds, subscriber names and event names are unchanged.

## Consequences

`identity/service` holds only use cases, ports, mail helpers and the `Service` type. Background triggers are easy to find in one place. The cost is a sixth possible folder for features that need background work, one more rule set in the architecture test, and two use cases (`Cleanup`, `RecordAudit`) that are now exported.

## Alternatives considered

- **Keep jobs and subscribers in `service/`** (0012): worked, but mixed two kinds of code in one folder.
- **Move `PasswordResetArgs` into `worker` as well**: the service would need to import `worker` to enqueue it, reversing the dependency.
- **A shared `internal/platform/background` package**: platform stays feature-free; the code is feature-specific.
