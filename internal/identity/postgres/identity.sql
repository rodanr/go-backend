-- ---------------------------------------------------------------- users

-- name: GetUserByID :one
SELECT * FROM users WHERE id = @id;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: GetUserForUpdate :one
SELECT * FROM users WHERE id = @id FOR NO KEY UPDATE;

-- name: CreateUser :exec
INSERT INTO users (id, email, password_hash, email_verified_at, failed_logins, locked_until, created_at, updated_at, version)
VALUES (@id, @email, @password_hash, @email_verified_at, @failed_logins, @locked_until, @created_at, @updated_at, @version);

-- name: UpdateUser :one
UPDATE users
SET password_hash = @password_hash,
    email_verified_at = @email_verified_at,
    failed_logins = @failed_logins,
    locked_until = @locked_until,
    updated_at = @updated_at,
    version = version + 1
WHERE id = @id
RETURNING *;

-- ------------------------------------------------------------- sessions

-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, created_at) VALUES (@id, @user_id, @created_at);

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeUserSessions :exec
UPDATE sessions SET revoked_at = @now WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: CreateAccessToken :exec
INSERT INTO access_tokens (token_hash, session_id, expires_at, created_at)
VALUES (@token_hash, @session_id, @expires_at, @created_at);

-- name: CreateRefreshToken :exec
INSERT INTO refresh_tokens (token_hash, session_id, expires_at, created_at)
VALUES (@token_hash, @session_id, @expires_at, @created_at);

-- name: AuthenticateAccessToken :one
-- The session join is what makes revocation immediate: a revoked session's
-- access tokens stop working at once, not when they expire.
SELECT s.user_id, s.id AS session_id
FROM access_tokens t
JOIN sessions s ON s.id = t.session_id
WHERE t.token_hash = @token_hash
  AND t.expires_at > @now
  AND s.revoked_at IS NULL;

-- name: UseRefreshToken :one
-- Atomic single-use: only the first caller to present a valid, unused token on a
-- live session gets a row back.
UPDATE refresh_tokens r
SET used_at = @now
FROM sessions s
WHERE r.token_hash = @token_hash
  AND r.used_at IS NULL
  AND r.expires_at > @now
  AND s.id = r.session_id
  AND s.revoked_at IS NULL
RETURNING r.session_id, s.user_id;

-- name: GetRefreshTokenState :one
SELECT session_id, used_at FROM refresh_tokens WHERE token_hash = @token_hash;

-- ---------------------------------------------------------- email tokens

-- name: CreateEmailToken :exec
INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at, created_at)
VALUES (@token_hash, @user_id, @purpose, @expires_at, @created_at);

-- name: InvalidateEmailTokens :exec
UPDATE email_tokens SET used_at = @now
WHERE user_id = @user_id AND purpose = @purpose AND used_at IS NULL;

-- name: ConsumeEmailToken :one
UPDATE email_tokens
SET used_at = @now
WHERE token_hash = @token_hash
  AND purpose = @purpose
  AND used_at IS NULL
  AND expires_at > @now
RETURNING user_id;

-- --------------------------------------------------------------- invites

-- name: CreateInvite :exec
INSERT INTO invites (code_hash, email, expires_at, created_at)
VALUES (@code_hash, @email, @expires_at, @created_at);

-- name: ConsumeInvite :one
UPDATE invites
SET used_at = @now, used_by = @used_by
WHERE code_hash = @code_hash
  AND email = @email
  AND used_at IS NULL
  AND expires_at > @now
RETURNING email;
