-- +goose NO TRANSACTION
-- squawk assumes a transaction (see .squawk.toml); this file deliberately runs without one.
-- squawk-ignore-file ban-concurrent-index-creation-in-transaction
-- +goose Up
-- CREATE INDEX CONCURRENTLY cannot run inside a transaction, so this file opts
-- out of goose's transaction wrapper. Each statement is its own transaction.
SET lock_timeout = '5s';
SET statement_timeout = '15min';

-- Serve the hourly cleanup (delete revoked sessions, delete idle sessions) without
-- scanning the whole table. If a build fails it can leave an INVALID index: check
-- pg_index.indisvalid and drop it before re-running (IF NOT EXISTS skips it).
CREATE INDEX CONCURRENTLY IF NOT EXISTS sessions_revoked_at_idx ON sessions (revoked_at) WHERE revoked_at IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS sessions_created_at_idx ON sessions (created_at);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS sessions_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS sessions_revoked_at_idx;
