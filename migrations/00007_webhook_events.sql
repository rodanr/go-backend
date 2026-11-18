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
-- +goose StatementEnd

-- +goose Down
-- squawk-ignore ban-drop-table
DROP TABLE webhook_events;
