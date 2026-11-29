-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- The audit log is append-only for the runtime role: it can insert and read, and
-- neither rewrite nor delete. Retention (one year) is the one deletion that has to
-- happen, so it runs through a function owned by the schema owner: the runtime
-- role may call it but cannot choose what it deletes, because the cutoff is fixed
-- inside. Someone who takes over the application can no longer erase the trail of
-- what they did, only wait for the year to pass.
REVOKE DELETE ON TABLE auth_audit_log FROM app;

CREATE FUNCTION purge_audit_log(batch integer) RETURNS bigint
    LANGUAGE plpgsql
    SECURITY DEFINER
    SET search_path = app, pg_temp
AS $$
DECLARE
    removed bigint;
BEGIN
    IF batch < 1 OR batch > 10000 THEN
        RAISE EXCEPTION 'batch must be between 1 and 10000';
    END IF;
    DELETE FROM auth_audit_log WHERE id IN (
        SELECT x.id FROM auth_audit_log x WHERE x.occurred_at < now() - interval '1 year' LIMIT batch);
    GET DIAGNOSTICS removed = ROW_COUNT;
    RETURN removed;
END;
$$;
REVOKE ALL ON FUNCTION purge_audit_log(integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION purge_audit_log(integer) TO app;
COMMENT ON FUNCTION purge_audit_log(integer) IS 'Deletes up to batch audit rows older than one year. SECURITY DEFINER so the runtime role needs no DELETE on the table.';

-- Rate-limit counters are rewritten on every request and are worthless after a
-- crash (the windows are a minute long), so they do not need the write-ahead log;
-- a lower fill factor lets the constant updates stay on the same page.
ALTER TABLE rate_limits SET UNLOGGED;
ALTER TABLE rate_limits SET (fillfactor = 70, autovacuum_vacuum_scale_factor = 0.02);

-- An invitation address is bounded like an account address. The table holds a
-- handful of short-lived rows, so validating in the same transaction costs nothing.
ALTER TABLE invites ADD CONSTRAINT invites_email_length_check CHECK (char_length(email) BETWEEN 3 AND 254) NOT VALID;
-- squawk-ignore constraint-missing-not-valid
ALTER TABLE invites VALIDATE CONSTRAINT invites_email_length_check;
-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- `make db-check` can prove the schema builds from scratch.
-- +goose StatementBegin
-- squawk-ignore ban-drop-constraint
ALTER TABLE invites DROP CONSTRAINT invites_email_length_check;
ALTER TABLE rate_limits RESET (fillfactor, autovacuum_vacuum_scale_factor);
ALTER TABLE rate_limits SET LOGGED;
-- squawk-ignore ban-drop-function
DROP FUNCTION purge_audit_log(integer);
GRANT DELETE ON TABLE auth_audit_log TO app;
-- +goose StatementEnd
