---
name: add-migration
description: Create a safe, forward-only database migration and refresh the schema snapshot. Use for any schema change.
allowed-tools: Bash(make migration *) Bash(make db-check) Bash(make db-update) Bash(make gen) Bash(make check)
---

# Add a migration

1. `make migration name=<feature>_<change>` creates the next numbered file with the safe header (`lock_timeout`, `statement_timeout`).
2. Follow `.claude/rules/migrations.md`: nullable columns first; backfill in batches; `CHECK ... NOT VALID` then `VALIDATE`; `CREATE INDEX CONCURRENTLY` in a `-- +goose NO TRANSACTION` file; named constraints and indexes (`<table>_<cols>_{pkey,key,idx,fkey,check}`); an index for every foreign key; `COMMENT ON TABLE`; `bigint` counters; expand/contract over two deploys for renames and type changes.
3. Never edit a migration that is already committed (a hook blocks it); add a new one.
4. If queries change, update `internal/features/<m>/adapters/postgres/*.sql` and run `make gen`. Keep PostgreSQL-18-only syntax out of sqlc-visible SQL (virtual generated columns, `RETURNING OLD/NEW`).
5. `make db-update` rebuilds a throwaway Postgres, applies every migration through `app migrate`, runs `sqlc vet` and squawk, and rewrites `db/schema.sql`. Commit that diff with the migration.
6. Ask the `sql-reviewer` agent to review lock safety when the table already holds data.
