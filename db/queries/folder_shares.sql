-- Standing folder shares. See docs/adr/0014.
--
-- A folder is a path and every path beneath it; '' is the whole space. Paths
-- are slugs joined by slashes, so they hold no LIKE wildcards.

-- UpsertFolderShare makes a folder share, or changes the permission of the
-- one there is.
-- name: UpsertFolderShare :one
INSERT INTO folder_shares (id, owner_id, space, path, principal_type, principal_id, permission)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (owner_id, space, path, principal_type, principal_id)
DO UPDATE SET permission = EXCLUDED.permission, updated_at = now()
RETURNING *;

-- name: DeleteFolderShare :execrows
DELETE FROM folder_shares
WHERE owner_id = $1 AND space = $2 AND path = $3 AND principal_type = $4 AND principal_id = $5;

-- FolderSharesByOwner lists an owner's folder shares with whom they name.
-- name: FolderSharesByOwner :many
SELECT f.*, u.email AS principal_email, u.name AS principal_name, g.slug AS group_slug, g.name AS group_name
FROM folder_shares f
LEFT JOIN users  u ON f.principal_type = 'user'  AND u.id = f.principal_id
LEFT JOIN groups g ON f.principal_type = 'group' AND g.id = f.principal_id
WHERE f.owner_id = $1
ORDER BY f.space, f.path, f.created_at;

-- FolderSharesCovering finds the folder shares a document of this owner's at
-- this address falls under: its folder's, and every folder's above it.
-- name: FolderSharesCovering :many
SELECT * FROM folder_shares
WHERE owner_id = sqlc.arg(owner_id)
  AND space = sqlc.arg(space)
  AND (path = '' OR sqlc.arg(doc_path)::text = path OR sqlc.arg(doc_path)::text LIKE path || '/%')
ORDER BY path, created_at;

-- OwnedDocumentsInFolder lists the owner's live documents in a folder and
-- beneath it: what a folder share reaches today.
-- name: OwnedDocumentsInFolder :many
SELECT id, space, path, slug, title FROM documents
WHERE created_by = sqlc.arg(owner_id)
  AND space = sqlc.arg(space)
  AND deleted_at IS NULL
  AND (sqlc.arg(folder)::text = '' OR path = sqlc.arg(folder)::text OR path LIKE sqlc.arg(folder)::text || '/%')
ORDER BY path, slug;

-- FolderGrantsInFolder lists the grants folder shares made to one principal
-- on the owner's documents in a folder: what unsharing the folder takes back
-- when asked to. Grants made any other way are not on it.
-- name: FolderGrantsInFolder :many
SELECT d.id FROM document_access a
JOIN documents d ON d.id = a.document_id
WHERE d.created_by = sqlc.arg(owner_id)
  AND d.space = sqlc.arg(space)
  AND (sqlc.arg(folder)::text = '' OR d.path = sqlc.arg(folder)::text OR d.path LIKE sqlc.arg(folder)::text || '/%')
  AND a.principal_type = sqlc.arg(principal_type)
  AND a.principal_id = sqlc.arg(principal_id)
  AND a.grant_reason = 'folder';

-- FolderSharesTo lists an owner's folder shares that reach a principal: made
-- to them, or to a group they are in.
-- name: FolderSharesTo :many
SELECT f.*, g.slug AS group_slug
FROM folder_shares f
LEFT JOIN groups g ON f.principal_type = 'group' AND g.id = f.principal_id
WHERE f.owner_id = sqlc.arg(owner_id)
  AND ((f.principal_type = sqlc.arg(principal_type)::principal_type AND f.principal_id = sqlc.arg(principal_id)::uuid)
       OR (f.principal_type = 'group' AND f.principal_id = ANY(sqlc.arg(group_ids)::uuid[])))
ORDER BY f.space, f.path;
