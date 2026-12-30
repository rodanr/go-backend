-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

CREATE TABLE notes (
    id          uuid        NOT NULL,
    -- The owning user. The foreign key is inline because this table is created
    -- (empty) after users; deleting the notes feature means deleting this file.
    owner_id    uuid        NOT NULL,
    title       text        NOT NULL,
    body        text        NOT NULL DEFAULT '',
    archived_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    version     bigint      NOT NULL DEFAULT 1,
    CONSTRAINT notes_pkey PRIMARY KEY (id),
    CONSTRAINT notes_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id),
    CONSTRAINT notes_title_check CHECK (char_length(title) BETWEEN 1 AND 200),
    CONSTRAINT notes_body_check CHECK (char_length(body) <= 10000),
    CONSTRAINT notes_version_check CHECK (version >= 1)
);

-- Serves "list my notes, newest first" with keyset pagination on id (UUIDv7),
-- plus a partial index for the default active-only list (archived_at IS NULL).
CREATE INDEX notes_owner_id_id_idx ON notes (owner_id, id DESC);
CREATE INDEX notes_owner_id_id_active_idx ON notes (owner_id, id DESC) WHERE archived_at IS NULL;

COMMENT ON TABLE notes IS 'Reference feature: personal notes owned by one user.';
-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so
-- `make db-check` can prove the schema builds from scratch.
-- squawk-ignore ban-drop-table
DROP TABLE notes;
