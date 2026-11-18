-- +goose Up
-- +goose StatementBegin
SET lock_timeout = '5s';
SET statement_timeout = '30s';

CREATE TABLE users (
    id                uuid        NOT NULL,
    email             text        NOT NULL,
    password_hash     text        NOT NULL,
    email_verified_at timestamptz,
    failed_logins     bigint      NOT NULL DEFAULT 0,
    locked_until      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    version           bigint      NOT NULL DEFAULT 1,
    CONSTRAINT users_pkey PRIMARY KEY (id),
    CONSTRAINT users_email_key UNIQUE (email),
    CONSTRAINT users_email_check CHECK (email = lower(email) AND char_length(email) BETWEEN 3 AND 254),
    CONSTRAINT users_failed_logins_check CHECK (failed_logins >= 0),
    CONSTRAINT users_version_check CHECK (version >= 1)
);
COMMENT ON TABLE users IS 'Accounts. Referenced by other modules'' tables as the only cross-module foreign key target.';

-- A session is one sign-in: the family of rotating refresh tokens plus the
-- access tokens issued from them. Revoking the session ends all of them.
CREATE TABLE sessions (
    id         uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    CONSTRAINT sessions_pkey PRIMARY KEY (id),
    CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
COMMENT ON TABLE sessions IS 'Sign-in sessions (refresh token families); revoked_at ends the session.';

-- Token tables store only the SHA-256 of the token, never the token.
CREATE TABLE access_tokens (
    token_hash bytea       NOT NULL,
    session_id uuid        NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT access_tokens_pkey PRIMARY KEY (token_hash),
    CONSTRAINT access_tokens_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT access_tokens_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions (id) ON DELETE CASCADE
);
CREATE INDEX access_tokens_session_id_idx ON access_tokens (session_id);
CREATE INDEX access_tokens_expires_at_idx ON access_tokens (expires_at);
COMMENT ON TABLE access_tokens IS 'Short-lived bearer tokens (SHA-256 hashes only).';

CREATE TABLE refresh_tokens (
    token_hash bytea       NOT NULL,
    session_id uuid        NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT refresh_tokens_pkey PRIMARY KEY (token_hash),
    CONSTRAINT refresh_tokens_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT refresh_tokens_session_id_fkey FOREIGN KEY (session_id) REFERENCES sessions (id) ON DELETE CASCADE
);
CREATE INDEX refresh_tokens_session_id_idx ON refresh_tokens (session_id);
CREATE INDEX refresh_tokens_expires_at_idx ON refresh_tokens (expires_at);
COMMENT ON TABLE refresh_tokens IS 'Single-use rotating refresh tokens; reuse of a used token revokes the session.';

CREATE TABLE email_tokens (
    token_hash bytea       NOT NULL,
    user_id    uuid        NOT NULL,
    purpose    text        NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT email_tokens_pkey PRIMARY KEY (token_hash),
    CONSTRAINT email_tokens_token_hash_check CHECK (octet_length(token_hash) = 32),
    CONSTRAINT email_tokens_purpose_check CHECK (purpose IN ('verify_email', 'reset_password')),
    CONSTRAINT email_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX email_tokens_user_id_purpose_idx ON email_tokens (user_id, purpose);
CREATE INDEX email_tokens_expires_at_idx ON email_tokens (expires_at);
COMMENT ON TABLE email_tokens IS 'Single-use email verification and password reset tokens (SHA-256 hashes only).';

CREATE TABLE invites (
    code_hash  bytea       NOT NULL,
    email      text        NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    used_by    uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT invites_pkey PRIMARY KEY (code_hash),
    CONSTRAINT invites_code_hash_check CHECK (octet_length(code_hash) = 32),
    CONSTRAINT invites_email_check CHECK (email = lower(email)),
    CONSTRAINT invites_used_by_fkey FOREIGN KEY (used_by) REFERENCES users (id) ON DELETE SET NULL
);
CREATE INDEX invites_used_by_idx ON invites (used_by);
CREATE INDEX invites_expires_at_idx ON invites (expires_at);
COMMENT ON TABLE invites IS 'Single-use signup invitations bound to an email address (SHA-256 hashes only).';
-- +goose StatementEnd

-- +goose Down
-- Forward-only: production never rolls back. This section exists so the schema
-- can be proven buildable.
-- squawk-ignore ban-drop-table
DROP TABLE invites, email_tokens, refresh_tokens, access_tokens, sessions, users;
