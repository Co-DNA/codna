-- Service tokens. See the table comment in the migration and docs/permissions.md.

-- name: CreateServiceToken :one
INSERT INTO service_tokens (id, user_id, name, token_hash, prefix, scope, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- The owner is joined in so the caller can tell a token management owns from
-- one an admin issued before there was management: only the first is
-- accepted.
-- name: GetServiceTokenByHash :one
SELECT t.*, u.kind AS owner_kind, u.is_active
FROM service_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.token_hash = $1;

-- name: ListServiceTokens :many
SELECT t.*, u.kind AS owner_kind
FROM service_tokens t
JOIN users u ON u.id = t.user_id
WHERE t.revoked_at IS NULL
ORDER BY t.created_at DESC;

-- name: RevokeServiceToken :execrows
UPDATE service_tokens SET revoked_at = now()
WHERE id = $1 AND revoked_at IS NULL;

-- Recorded at most once a minute. A token used by a poller every few seconds
-- would otherwise turn every read into a write.
-- name: TouchServiceToken :exec
UPDATE service_tokens SET last_used_at = now()
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');
