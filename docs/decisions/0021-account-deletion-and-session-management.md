# 0021 Account deletion is a tombstone and an event; sessions can be listed and ended

- Status: accepted
- Date: 2026-11-29

## Context

The template had no way to delete an account (`notes.owner_id` deliberately has no cascade) and no way for a user to see or end a single sign-in: only "log out here" and "log out everywhere". Both gaps matter before real users' data is stored: erasure is a legal duty in many places, and a stolen session cannot be found or ended without a device list.

## Decision

- **Deletion keeps the row and erases the person.** `POST /v1/me/delete` (password required, wrong guesses count toward the lockout) turns the user row into a tombstone: the email becomes `deleted-<id>@invalid` (not a parseable address, so nobody can sign in or reset it, and the real address is free to register again), the password hash is cleared, `deleted_at` is set; every session and pending email link ends. The row and its id stay, so other features' foreign keys and the audit log (which holds ids only) remain valid.
- **Other features erase their own data from an event.** Identity publishes `identity.account_deleted` (ids only). Each feature that holds data about the user subscribes in its `worker/` package and erases it, idempotently and in batches (`notes` deletes the user's notes). Identity never reaches into another feature, and nothing needs a cross-feature transaction. The scaffold generates the subscriber for a new feature.
- **Sessions are listable and revocable.** `GET /v1/auth/sessions` lists the caller's sessions that can still be refreshed (the current one marked, each with its latest end date); `DELETE /v1/auth/sessions/{id}` ends one. A session of another user, an unknown one and an ended one all answer 404.

## Consequences

- Erasure of other features' data is eventual (a job), and a failed subscriber is visible: `job failed` log lines and `jobs_discarded_last_hour`.
- The tombstone row is never removed by the template. A project that wants that adds a cleanup once every subscriber has run.
- What the template does not decide: a grace period, a data export, retention of data that must be kept. They are listed in `docs/extending.md`.
- New migration 00008 (`users.deleted_at`), new spec paths, the notes `worker/` package.

## Alternatives considered

- **Delete the user row.** Needs every feature's rows gone first (foreign keys) and orphans or breaks the audit log. Rejected.
- **Cascade deletes in the database.** Couples features through the schema and erases silently. Rejected: erasure is a decision each feature makes.
- **A synchronous call from identity into each feature.** Breaks the feature boundaries (ADR 0001/0017). Rejected for the event.
