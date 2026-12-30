-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- One row per accepted webhook delivery. The primary key makes receiving
-- idempotent: providers retry, and the second delivery of an event is ignored.
-- Raw payloads are deliberately not stored (they can hold personal data);
-- handlers re-fetch the current state from the provider by event id.
CREATE TABLE webhook_events (
    provider     text        NOT NULL,
    event_id     text        NOT NULL,
    event_type   text        NOT NULL,
    received_at  timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    CONSTRAINT webhook_events_pkey PRIMARY KEY (provider, event_id),
    CONSTRAINT webhook_events_provider_check CHECK (char_length(provider) BETWEEN 1 AND 50),
    CONSTRAINT webhook_events_event_id_check CHECK (char_length(event_id) BETWEEN 1 AND 255)
);
CREATE INDEX webhook_events_received_at_idx ON webhook_events (received_at);
COMMENT ON TABLE webhook_events IS 'Deduplication and processing state of received provider webhooks (no payloads).';

-- Fixed-window request counters shared by every instance. Keys are opaque strings
-- built by callers (a client IP, or a hash of an email address: never the address).
-- Counters are rewritten on every request and are worthless after a crash (windows
-- are a minute long), so UNLOGGED + lower fillfactor avoids WAL churn and bloat.
CREATE UNLOGGED TABLE rate_limits (
    key          text        NOT NULL,
    window_start timestamptz NOT NULL,
    hits         bigint      NOT NULL,
    CONSTRAINT rate_limits_pkey PRIMARY KEY (key),
    CONSTRAINT rate_limits_key_check CHECK (char_length(key) BETWEEN 1 AND 200),
    CONSTRAINT rate_limits_hits_check CHECK (hits >= 1)
) WITH (fillfactor = 70, autovacuum_vacuum_scale_factor = 0.02);
CREATE INDEX rate_limits_window_start_idx ON rate_limits (window_start);
COMMENT ON TABLE rate_limits IS 'Fixed-window rate limit counters shared across instances; old windows are purged hourly.';

-- Client idempotency keys scoped per principal with crash-recovery leases so
-- retrying a timed-out POST replays the original response without duplicating work.
CREATE TABLE idempotency_keys (
    principal_id     uuid        NOT NULL,
    key              text        NOT NULL,
    request_hash     bytea       NOT NULL,
    status           text        NOT NULL CHECK (status IN ('in_progress', 'done')),
    locked_until     timestamptz NOT NULL,
    response_status  bigint,
    response_headers jsonb,
    response_body    bytea,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT idempotency_keys_pkey PRIMARY KEY (principal_id, key),
    CONSTRAINT idempotency_keys_key_check CHECK (char_length(key) BETWEEN 1 AND 128)
);
CREATE INDEX idempotency_keys_created_at_idx ON idempotency_keys (created_at);
COMMENT ON TABLE idempotency_keys IS 'Client idempotency keys scoped per principal with crash-recovery leases; purged after retention.';
-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- `make db-check` can prove the schema builds from scratch.
-- squawk-ignore ban-drop-table
DROP TABLE idempotency_keys, rate_limits, webhook_events;
