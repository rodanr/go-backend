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
SET email = @email,
    password_hash = @password_hash,
    email_verified_at = @email_verified_at,
    failed_logins = @failed_logins,
    locked_until = @locked_until,
    deleted_at = @deleted_at,
    updated_at = @updated_at,
    version = version + 1
WHERE id = @id
RETURNING *;

-- ------------------------------------------------------------- sessions

-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, created_at) VALUES (@id, @user_id, @created_at);

-- name: RevokeSession :exec
UPDATE sessions SET revoked_at = @now WHERE id = @id AND revoked_at IS NULL;

-- name: ListUserSessions :many
-- The user's sessions that can still be refreshed (a live, unused refresh token)
-- and are younger than the maximum session age.
SELECT s.id, s.created_at FROM sessions s
WHERE s.user_id = @user_id
  AND s.revoked_at IS NULL
  AND s.created_at > @oldest_session
  AND EXISTS (SELECT 1 FROM refresh_tokens r WHERE r.session_id = s.id AND r.used_at IS NULL AND r.expires_at > @now)
ORDER BY s.created_at DESC, s.id DESC
LIMIT @row_limit;

-- name: RevokeUserSession :execrows
UPDATE sessions SET revoked_at = @now WHERE id = @id AND user_id = @user_id AND revoked_at IS NULL;

-- name: InvalidateUserEmailTokens :exec
UPDATE email_tokens SET used_at = @now WHERE user_id = @user_id AND used_at IS NULL;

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
-- live session gets a row back. A session started before @oldest_session is too
-- old: refreshing never extends a session past its maximum age.
UPDATE refresh_tokens r
SET used_at = @now
FROM sessions s
WHERE r.token_hash = @token_hash
  AND r.used_at IS NULL
  AND r.expires_at > @now
  AND s.id = r.session_id
  AND s.revoked_at IS NULL
  AND s.created_at > @oldest_session
RETURNING r.session_id, s.user_id;

-- name: GetRefreshTokenState :one
SELECT session_id, used_at FROM refresh_tokens WHERE token_hash = @token_hash;

-- ---------------------------------------------------------- email tokens

-- name: CreateEmailToken :exec
INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at, created_at)
VALUES (@token_hash, @user_id, @purpose, @expires_at, @created_at);

-- name: PeekEmailToken :one
-- Reads a still-valid token without consuming it, so the caller can check
-- something (the signup password) before burning the link.
SELECT user_id FROM email_tokens
WHERE token_hash = @token_hash AND purpose = @purpose AND used_at IS NULL AND expires_at > @now;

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
-- Validity depends only on the invite and the address, never on whether an account
-- exists yet, so redeeming it first leaks nothing about registered emails.
UPDATE invites
SET used_at = @now
WHERE code_hash = @code_hash
  AND email = @email
  AND used_at IS NULL
  AND expires_at > @now
RETURNING email;

-- name: LinkInviteUser :exec
UPDATE invites SET used_by = @used_by WHERE code_hash = @code_hash;

-- ------------------------------------------------------------ audit log

-- name: InsertAuditEntry :exec
-- Idempotent: events are delivered at least once, event_id is unique.
INSERT INTO auth_audit_log (id, event_id, user_id, event_type, occurred_at, details)
VALUES (@id, @event_id, @user_id, @event_type, @occurred_at, @details)
ON CONFLICT (event_id) DO NOTHING;

-- ---------------------------------------------------------------- cleanup

-- name: DeleteExpiredAccessTokens :execrows
DELETE FROM access_tokens WHERE token_hash IN (
    SELECT x.token_hash FROM access_tokens x WHERE x.expires_at < @cutoff LIMIT @batch);

-- name: DeleteExpiredRefreshTokens :execrows
DELETE FROM refresh_tokens WHERE token_hash IN (
    SELECT x.token_hash FROM refresh_tokens x WHERE x.expires_at < @cutoff LIMIT @batch);

-- name: DeleteExpiredEmailTokens :execrows
DELETE FROM email_tokens WHERE token_hash IN (
    SELECT x.token_hash FROM email_tokens x WHERE x.expires_at < @cutoff LIMIT @batch);

-- name: DeleteExpiredInvites :execrows
DELETE FROM invites WHERE code_hash IN (
    SELECT x.code_hash FROM invites x WHERE x.expires_at < @cutoff LIMIT @batch);

-- name: DeleteRevokedSessions :execrows
-- Sessions that were revoked long ago, and sessions that simply went idle: no
-- refresh token left (all expired and cleaned up) and created before the cutoff.
DELETE FROM sessions WHERE id IN (
    SELECT x.id FROM sessions x
    WHERE x.revoked_at < @cutoff
       OR (x.created_at < @cutoff
           AND NOT EXISTS (SELECT 1 FROM refresh_tokens r WHERE r.session_id = x.id))
    LIMIT @batch);

-- name: PurgeAuditLog :one
-- Retention of the audit log. The runtime role cannot DELETE from the table (it is
-- append-only for it); this function, owned by the schema owner, deletes up to
-- @batch rows older than its built-in one-year cutoff and returns how many.
SELECT purge_audit_log(@batch::integer)::bigint AS removed;
