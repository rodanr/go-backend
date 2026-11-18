-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- Security-relevant account events, written by a subscriber of the identity
-- module's published events (never inline in the request).
CREATE TABLE auth_audit_log (
    id          uuid        NOT NULL,
    -- The event id makes the subscriber idempotent: redelivery inserts nothing.
    event_id    uuid        NOT NULL,
    user_id     uuid,
    event_type  text        NOT NULL,
    occurred_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    details     jsonb       NOT NULL DEFAULT '{}'::jsonb,
    CONSTRAINT auth_audit_log_pkey PRIMARY KEY (id),
    CONSTRAINT auth_audit_log_event_id_key UNIQUE (event_id),
    CONSTRAINT auth_audit_log_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX auth_audit_log_user_id_occurred_at_idx ON auth_audit_log (user_id, occurred_at DESC);
CREATE INDEX auth_audit_log_occurred_at_idx ON auth_audit_log (occurred_at);
COMMENT ON TABLE auth_audit_log IS 'Append-only log of account security events (sign-ins, failures, password changes).';
-- +goose StatementEnd

-- +goose Down
-- squawk-ignore ban-drop-table
DROP TABLE auth_audit_log;
