---
paths:
  - "db/migrations/**"
  - "db/**"
---

# Migration rules

- Forward-only and immutable: once merged, never edit a migration; add a new one. (The template's baseline was squashed once, on 2026-11-29, before its first use: ADR 0018. That exception is spent.) A hook blocks edits to committed migrations.
- Create with `make migration name=<feature>_<change>` (sequential numbering; the feature in the name lets you find a feature's schema history, for example `00012_notes_add_tags`).
- Start every file with `SET lock_timeout = '5s';` (a blocked DDL fails fast instead of queueing and stalling traffic) and `SET statement_timeout = '30s';` (raise it deliberately for a known slow step; squawk requires one).
- Safe changes only on live tables: add nullable columns; backfill in batches; add `CHECK … NOT VALID` then `VALIDATE CONSTRAINT`; `CREATE INDEX CONCURRENTLY` in a file marked `-- +goose NO TRANSACTION`. Never add a volatile `DEFAULT` to an existing large table.
- Expand/contract across two deploys for renames and type changes.
- Naming: tables plural snake_case; constraints and indexes explicit `<table>_<cols>_{pkey,key,idx,fkey,check}` so the repository can map violations by name. Index every foreign key. Add `COMMENT ON TABLE`.
- Types: `uuid` keys generated in Go, `timestamptz`, `text` + named `CHECK` instead of enums, `version bigint NOT NULL DEFAULT 1` on entities (squawk flags 32-bit integers).
- Runtime role `app` gets DML through default privileges (migration 00001); never grant more. Roles are created outside migrations.
- Keep a `-- +goose Down` section only so the schema can be proven buildable; production never rolls back. Silence squawk's `ban-drop-table` there with `-- squawk-ignore ban-drop-table`.
