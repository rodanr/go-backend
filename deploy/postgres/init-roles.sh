#!/bin/sh
# Local development bootstrap, run once by the postgres image on first start.
# Production equivalent: docs/deploy.md ("Database roles").
set -eu

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE app_owner LOGIN PASSWORD 'app_owner';
CREATE ROLE app       LOGIN PASSWORD 'app';

-- Only the owner may create objects; nobody gets the default public schema.
ALTER DATABASE app OWNER TO app_owner;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA app AUTHORIZATION app_owner;

ALTER ROLE app_owner SET search_path = app;
ALTER ROLE app       SET search_path = app;

-- Safety timeouts for the runtime role. Set on the role (not as connection
-- parameters) because connection poolers drop startup parameters.
ALTER ROLE app SET statement_timeout = '10s';
ALTER ROLE app SET lock_timeout = '5s';
ALTER ROLE app SET idle_in_transaction_session_timeout = '30s';
ALTER ROLE app SET transaction_timeout = '60s';

-- Read-only role for tooling that inspects the schema (never the runtime role).
CREATE ROLE app_ro LOGIN PASSWORD 'app_ro';
GRANT USAGE ON SCHEMA app TO app_ro;
ALTER DEFAULT PRIVILEGES FOR ROLE app_owner IN SCHEMA app GRANT SELECT ON TABLES TO app_ro;
ALTER ROLE app_ro SET search_path = app;
SQL
