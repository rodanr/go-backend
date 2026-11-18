-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- The audit log is append-only for the runtime role: it may insert, read and (for
-- retention cleanup) delete, but never rewrite history. Default privileges granted
-- UPDATE when the table was created; take it back.
REVOKE UPDATE ON TABLE auth_audit_log FROM app;
-- +goose StatementEnd

-- +goose Down
GRANT UPDATE ON TABLE auth_audit_log TO app;
