# 0009 River jobs, transactional event delivery and queued mail

- Status: accepted
- Date: 2026-11-18

## Context

Business writes must trigger follow-up work (audit entries, emails, provider calls) without losing it on a crash and without doing it for a rolled-back change. The server must stay a single binary on one small host with Postgres as its only infrastructure.

## Decision

- **River (free, MPL-2.0) is the only job system**, wrapped in `platform/jobs` so no module imports it. Its migrations are vendored into a goose file (`00005_river.sql`, exempt from project lint rules) so there is one ordered schema history; upgrading River means adding a new migration (docs/extending.md).
- **Events are delivered through the outbox.** A Store publishes the aggregate's events inside the writing transaction; `events.Outbox` inserts one `event.deliver` job per subscriber in that same transaction. Delivery is at least once, unique per (event, subscriber), and handlers are idempotent. Modules subscribe in `RegisterSubscribers` using the producing module's public `events` package.
- **Process roles:** `APP_ROLE=api` builds an insert-only runner (it can enqueue but never executes jobs), `worker` and `all` execute them. Workers need a session-mode connection (`DATABASE_DIRECT_URL`).
- **Email is queued, never sent in a request.** `mail.Queue.Send` enqueues a `mail.send` job; an SMTP adapter (stdlib, explicit timeouts, STARTTLS, header-injection defence) delivers it. Without SMTP configuration, development logs mail and production jobs fail and retry rather than dropping messages.
- **Webhooks** are received by `platform/webhook`: verify the signature over the raw body, record the event id (duplicates acknowledged and ignored), enqueue a processing job in the same transaction. No payloads are stored.
- **Bounded exception to "job args are ids only":** event envelopes (the event is the message) and rendered emails (they contain single-use tokens that expire within a day; River deletes completed jobs after an hour).

## Consequences

- API-only deployments still enqueue work; a separate worker process (or the `all` role) must run for it to execute.
- Token-bearing email jobs sit in the database briefly; anyone with database access could read them, which already implies far more access than a one-hour reset token grants.
- The deliver job is generic, so one slow subscriber retries independently without affecting others.

## Alternatives considered

Inngest or Temporal for workflows (extra service; kept as per-project extension behind a port); an in-process event bus (events lost on crash); sending email inline (slow, timing side channel, fails the request on provider outages); storing a derived token instead of the plaintext in the job (adds a signing key and rotation concerns for little gain).
