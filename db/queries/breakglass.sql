-- Break-glass without reading: what management may know about documents, and
-- may do to them. Nothing here selects a title, a path, a slug, tags or
-- content -- an address is derived from the title, so it is content too.

-- FindDocumentsByMetadata pages through documents by what management may
-- see: owner, space, status, dates, sharing, quarantine. Keyset pagination on
-- the id.
-- name: FindDocumentsByMetadata :many
SELECT d.id, d.space, d.status, d.created_by, d.created_at, d.updated_at,
       d.deleted_at, d.quarantined_at
FROM documents d
WHERE (sqlc.narg(owner)::uuid IS NULL OR d.created_by = sqlc.narg(owner)::uuid)
  AND (sqlc.narg(space)::space IS NULL OR d.space = sqlc.narg(space)::space)
  AND (sqlc.narg(status)::document_status IS NULL OR d.status = sqlc.narg(status)::document_status)
  AND (sqlc.narg(deleted)::bool IS NULL OR (d.deleted_at IS NOT NULL) = sqlc.narg(deleted)::bool)
  AND (sqlc.narg(quarantined)::bool IS NULL OR (d.quarantined_at IS NOT NULL) = sqlc.narg(quarantined)::bool)
  AND (sqlc.narg(created_after)::timestamptz IS NULL OR d.created_at >= sqlc.narg(created_after)::timestamptz)
  AND (sqlc.narg(created_before)::timestamptz IS NULL OR d.created_at < sqlc.narg(created_before)::timestamptz)
  AND (sqlc.narg(updated_after)::timestamptz IS NULL OR d.updated_at >= sqlc.narg(updated_after)::timestamptz)
  AND (sqlc.narg(updated_before)::timestamptz IS NULL OR d.updated_at < sqlc.narg(updated_before)::timestamptz)
  AND (sqlc.narg(shared_type)::principal_type IS NULL OR EXISTS (
        SELECT 1 FROM document_access a WHERE a.document_id = d.id
          AND a.principal_type = sqlc.narg(shared_type)::principal_type
          AND a.principal_id = sqlc.narg(shared_id)::uuid))
  AND (NOT sqlc.arg(shared_any)::bool OR EXISTS (SELECT 1 FROM document_access a WHERE a.document_id = d.id))
  AND (NOT sqlc.arg(shared_none)::bool OR NOT EXISTS (SELECT 1 FROM document_access a WHERE a.document_id = d.id))
  AND d.id > sqlc.arg(after)::uuid
ORDER BY d.id
LIMIT sqlc.arg(row_limit);

-- name: DocumentMetadata :one
SELECT d.id, d.space, d.status, d.created_by, d.created_at, d.updated_at,
       d.deleted_at, d.quarantined_at
FROM documents d
WHERE d.id = $1;

-- Who each document is shared with, named: an email for a person, a slug for
-- a group.
-- name: GrantsWithLabels :many
SELECT a.id, a.document_id, a.principal_type, a.principal_id, a.permission,
       a.granted_by, a.grant_reason, a.batch_id, a.created_at,
       u.email AS principal_email, g.slug AS principal_slug
FROM document_access a
LEFT JOIN users u ON a.principal_type = 'user' AND u.id = a.principal_id
LEFT JOIN groups g ON a.principal_type = 'group' AND g.id = a.principal_id
WHERE a.document_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY a.document_id, a.created_at;

-- name: PeopleByIDs :many
SELECT id, email, name, is_active FROM users WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- QuarantineDocument takes the document's row lock, so a share racing it
-- either commits first -- and its grant is moved aside with the rest -- or
-- waits and finds the document quarantined.
-- name: QuarantineDocument :one
UPDATE documents SET quarantined_at = now()
WHERE id = $1 AND quarantined_at IS NULL
RETURNING quarantined_at;

-- name: ReleaseDocument :execrows
UPDATE documents SET quarantined_at = NULL
WHERE id = $1 AND quarantined_at IS NOT NULL;

-- name: DeleteDocumentAccess :many
DELETE FROM document_access
WHERE document_id = sqlc.arg(document_id)
  AND (sqlc.narg(principal_type)::principal_type IS NULL OR
       (principal_type = sqlc.narg(principal_type)::principal_type AND principal_id = sqlc.narg(principal_id)::uuid))
RETURNING *;

-- name: CreateQuarantine :one
INSERT INTO document_quarantines (id, document_id, reason, saved_grants)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ActiveQuarantine :one
SELECT * FROM document_quarantines WHERE document_id = $1 AND released_at IS NULL;

-- name: CloseQuarantine :exec
UPDATE document_quarantines SET released_at = now(), restored_sharing = $2
WHERE id = $1;

-- name: QuarantinesForDocument :many
SELECT * FROM document_quarantines WHERE document_id = $1 ORDER BY quarantined_at DESC;

-- RestoreGrant gives back a grant a quarantine moved aside, as it was: who
-- made it, why, and when. A grant made since -- there can be none while
-- quarantined, but release must not fail on one -- wins.
-- name: RestoreGrant :execrows
INSERT INTO document_access (id, document_id, principal_type, principal_id, permission,
                             granted_by, grant_reason, batch_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (document_id, principal_type, principal_id) DO NOTHING;

-- Taken by a share before it grants, so it waits for a quarantine in
-- progress and then sees it.
-- name: LockDocumentForShare :one
SELECT quarantined_at FROM documents WHERE id = $1 FOR SHARE;
