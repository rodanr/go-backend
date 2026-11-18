---
paths:
  - "migrations/**"
  - "db/**"
---

# Migration rules

- Forward-only and immutable: once merged, never edit a migration; add a new one. A hook blocks edits to committed migrations.
- Create with `make migration name=<verb>_<object>` (sequential numbering).
- Start every file with `SET lock_timeout = '5s';` so a blocked DDL fails fast instead of queueing and stalling traffic.
- Safe changes only on live tables: add nullable columns; backfill in batches; add `CHECK … NOT VALID` then `VALIDATE CONSTRAINT`; `CREATE INDEX CONCURRENTLY` in a file marked `-- +goose NO TRANSACTION`. Never add a volatile `DEFAULT` to an existing large table.
- Expand/contract across two deploys for renames and type changes.
- Naming: tables plural snake_case; constraints and indexes explicit `<table>_<cols>_{pkey,key,idx,fkey,check}` so the Store can map violations by name. Index every foreign key. Add `COMMENT ON TABLE`.
- Types: `uuid` keys generated in Go, `timestamptz`, `text` + named `CHECK` instead of enums, `version int NOT NULL DEFAULT 1` on aggregates.
- Runtime role `app` gets DML through default privileges (migration 00001); never grant more. Roles are created outside migrations.
- Keep a `-- +goose Down` section only so `make db-check` can prove the schema builds; production never rolls back.
