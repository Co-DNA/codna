-- What management did. Append-only: there is a query to add a row and one to
-- read them, and none to change or remove one.

-- name: RecordManagementAudit :exec
INSERT INTO management_audit (
    id, action, via, token_id, target_user_id, target_group_id,
    target_document_id, details, request_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- Newest first, keyset-paginated on the time: `before` is the created_at of the
-- last row of the previous page.
-- name: ListManagementAudit :many
SELECT * FROM management_audit
WHERE (sqlc.narg(target_user_id)::uuid IS NULL OR target_user_id = sqlc.narg(target_user_id)::uuid)
  AND (sqlc.narg(target_document_id)::uuid IS NULL OR target_document_id = sqlc.narg(target_document_id)::uuid)
  AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action)::text)
  AND (sqlc.narg(before)::timestamptz IS NULL OR created_at < sqlc.narg(before)::timestamptz)
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ManagementPrincipalExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND kind = 'management')::bool;

-- name: EveryoneGroupExists :one
SELECT EXISTS (SELECT 1 FROM groups WHERE id = $1 AND kind = 'everyone')::bool;
