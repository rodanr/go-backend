-- +goose NO TRANSACTION
-- +goose Up
SET lock_timeout = '5s';
SET statement_timeout = '10min';

-- The default list (archived notes hidden) filters on archived_at IS NULL. With
-- only (owner_id, id DESC) an owner with many archived notes makes every page
-- skip over them; this partial index holds just the active ones. CONCURRENTLY, so
-- it is also safe to add to a table that already holds data (hence no transaction).
-- goose runs this file outside a transaction (see NO TRANSACTION above).
-- squawk-ignore ban-concurrent-index-creation-in-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS notes_owner_id_id_active_idx ON notes (owner_id, id DESC) WHERE archived_at IS NULL;

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- `make db-check` can prove the schema builds from scratch.
-- squawk-ignore require-concurrent-index-deletion
DROP INDEX IF EXISTS notes_owner_id_id_active_idx;
