-- name: GetNote :one
SELECT * FROM notes WHERE id = @id AND owner_id = @owner_id;

-- name: GetNoteForUpdate :one
-- The owner is checked by the aggregate, not here, so a note that belongs to
-- someone else is reported exactly like one that does not exist.
SELECT * FROM notes WHERE id = @id FOR NO KEY UPDATE;

-- name: ListNotes :many
SELECT * FROM notes
WHERE owner_id = @owner_id
  AND (@include_archived::boolean OR archived_at IS NULL)
  AND (sqlc.narg(after)::uuid IS NULL OR id < sqlc.narg(after)::uuid)
ORDER BY id DESC
LIMIT @row_limit;

-- name: CreateNote :exec
INSERT INTO notes (id, owner_id, title, body, archived_at, created_at, updated_at, version)
VALUES (@id, @owner_id, @title, @body, @archived_at, @created_at, @updated_at, @version);

-- name: UpdateNote :one
UPDATE notes
SET title = @title,
    body = @body,
    archived_at = @archived_at,
    updated_at = @updated_at,
    version = version + 1
WHERE id = @id
RETURNING *;
