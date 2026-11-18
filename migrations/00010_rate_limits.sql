-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

-- Fixed-window request counters shared by every instance. Keys are opaque strings
-- built by callers (a client IP, or a hash of an email address: never the address).
CREATE TABLE rate_limits (
    key          text        NOT NULL,
    window_start timestamptz NOT NULL,
    hits         bigint      NOT NULL,
    CONSTRAINT rate_limits_pkey PRIMARY KEY (key),
    CONSTRAINT rate_limits_key_check CHECK (char_length(key) BETWEEN 1 AND 200),
    CONSTRAINT rate_limits_hits_check CHECK (hits >= 1)
);
CREATE INDEX rate_limits_window_start_idx ON rate_limits (window_start);
COMMENT ON TABLE rate_limits IS 'Fixed-window rate limit counters shared across instances; old windows are purged hourly.';
-- +goose StatementEnd

-- +goose Down
-- squawk-ignore ban-drop-table
DROP TABLE rate_limits;
