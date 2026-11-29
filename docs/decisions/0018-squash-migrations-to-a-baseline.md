# 0018 The migrations are squashed once into a clean baseline

- Status: accepted (a one-time exception to [0004](0004-goose-migrations-forward-only.md); the immutability rule applies in full from this decision on)
- Date: 2026-11-29

## Context

ADR 0004 makes migrations forward-only and immutable once merged, which protects databases that already ran them. While the template was being built, ten migrations accumulated in the order the ideas arrived, not in a logical order: the audit log, the session cleanup indexes and the "audit log is append-only" revoke were three afterthought files for identity; the notes table and its owner foreign key were two files because the foreign key needed the users table; and two platform tables (webhook events, rate limits) were scattered between feature files. Nothing real had applied them: no shared database, no released version in use. Every project derived from the template inherits this history forever, so the cleanest moment to fix it is before first use.

## Decision

Rewrite the history once, into five files grouped by what they are, in dependency order:

| File | Holds |
| --- | --- |
| `00001_init_schema_grants.sql` | schema, grants, default privileges (unchanged) |
| `00002_platform.sql` | `webhook_events`, `rate_limits` |
| `00003_river.sql` | the vendored River job queue (renamed from `00005`, byte-identical) |
| `00004_identity.sql` | users, sessions, tokens, invites, the audit log (append-only for the runtime role) and the session cleanup indexes |
| `00005_notes.sql` | the notes table with its owner foreign key inline (deleting the feature means deleting this one file) |

The proof that nothing changed: the schema rebuilt from the five files equals the old snapshot except two table comments whose wording changed from "module" to "feature", the full database check (apply, roll back to zero, re-apply, `sqlc vet`, `squawk`) passes, and River's SQL is byte-identical. The cleanup indexes are plain `CREATE INDEX` now, because their table is created in the same file; a table that already holds data still needs `CREATE INDEX CONCURRENTLY` in a migration without a transaction.

The feature scaffolder no longer appends the owner foreign key: the reference migration already contains it.

## Consequences

- Any database created from the old ten files is not compatible with the new history: recreate it (`make reset-db` locally). Projects already derived from the template keep their own copy of the old files and are unaffected; they should not adopt this rewrite.
- The migration immutability check, the Claude hook and ADR 0004 apply again from here on. This is the only squash; later cleanup is a new migration.
- Squashing made the history shorter and ordered. The cost is that the history no longer shows how the schema evolved during the template's construction, which git still does.

## Alternatives considered

- **Keep the ten files.** Zero risk, but every derived project would carry the afterthought files permanently.
- **Squash into one file.** Simplest, but it would put platform, queue, identity and notes tables in one file, so deleting the notes example would require editing a shared migration.
