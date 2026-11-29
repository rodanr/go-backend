-- name: GetNote :one
SELECT * FROM notes WHERE id = @id AND owner_id = @owner_id;

-- name: GetNoteForUpdate :one
-- The owner is checked by the aggregate, not here, so a note that belongs to
-- someone else is reported exactly like one that does not exist.
SELECT * FROM notes WHERE id = @id FOR NO KEY UPDATE;

-- name: ListActiveNotes :many
-- The default list: archived notes hidden. A separate query (not a boolean
-- parameter) so the planner can use the partial index on archived_at IS NULL.
SELECT * FROM notes
WHERE owner_id = @owner_id
  AND archived_at IS NULL
  -- coalesce, not `IS NULL OR`: with a generic prepared plan the OR cannot be used
  -- as an index condition and deep pages would scan every earlier row.
  AND id < coalesce(sqlc.narg(after)::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid)
ORDER BY id DESC
LIMIT @row_limit;

-- name: ListAllNotes :many
-- The list with archived notes included.
SELECT * FROM notes
WHERE owner_id = @owner_id
  AND id < coalesce(sqlc.narg(after)::uuid, 'ffffffff-ffff-ffff-ffff-ffffffffffff'::uuid)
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

-- name: DeleteNotesOfOwner :execrows
-- Erasing a user's data: a batch of their notes. Called until nothing is left.
DELETE FROM notes WHERE id IN (SELECT n.id FROM notes n WHERE n.owner_id = @owner_id LIMIT @batch);
