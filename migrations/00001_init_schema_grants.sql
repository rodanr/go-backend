-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- The `app` schema and both roles are created outside migrations (compose init
-- script locally, docs/deploy.md in production) because roles are cluster-wide
-- and managed providers do not let a migration create them.
CREATE SCHEMA IF NOT EXISTS app;

-- The runtime role gets DML on everything the schema owner creates from now on.
GRANT USAGE ON SCHEMA app TO app;
ALTER DEFAULT PRIVILEGES FOR ROLE app_owner IN SCHEMA app
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO app;
ALTER DEFAULT PRIVILEGES FOR ROLE app_owner IN SCHEMA app
    GRANT USAGE, SELECT ON SEQUENCES TO app;

-- goose creates its history table before this migration runs, so the default
-- privileges above do not cover it. Readiness reads it to confirm the schema is
-- current; the runtime role never writes to it.
GRANT SELECT ON TABLE app.goose_db_version TO app;
-- +goose StatementEnd

-- +goose Down
-- Forward-only: migrations are never reversed in production. This section
-- exists so `make db-check` can prove the schema builds from scratch.
-- +goose StatementBegin
ALTER DEFAULT PRIVILEGES FOR ROLE app_owner IN SCHEMA app
    REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM app;
ALTER DEFAULT PRIVILEGES FOR ROLE app_owner IN SCHEMA app
    REVOKE USAGE, SELECT ON SEQUENCES FROM app;
REVOKE USAGE ON SCHEMA app FROM app;
-- +goose StatementEnd
-- throwaway edit to prove the CI check fails
