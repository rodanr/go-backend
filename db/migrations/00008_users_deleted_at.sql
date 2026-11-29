-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- A deleted account keeps its row (and id) so the foreign keys of other features
-- and the audit log stay valid, but loses everything personal: the application
-- replaces the email with a tombstone address and clears the password hash.
ALTER TABLE users ADD COLUMN deleted_at timestamptz;
COMMENT ON COLUMN users.deleted_at IS 'When the account was deleted. The row stays as an anonymous tombstone (no email, no password) so ids referenced elsewhere remain valid.';
-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- `make db-check` can prove the schema builds from scratch.
-- +goose StatementBegin
-- squawk-ignore ban-drop-column
ALTER TABLE users DROP COLUMN deleted_at;
-- +goose StatementEnd
