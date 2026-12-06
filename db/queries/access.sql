-- name: GrantAccess :one
INSERT INTO document_access (
    id, document_id, principal_type, principal_id, permission,
    granted_by, grant_reason, batch_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (document_id, principal_type, principal_id)
DO UPDATE SET
    permission   = EXCLUDED.permission,
    -- A grant stays its first sharer's when somebody else raises it, so an
    -- editor can never take back a share they did not make; the raise is in
    -- access_events. The creator raising it makes it theirs, and so does
    -- anyone raising one whose sharer is gone (adr/0020).
    granted_by   = CASE
        WHEN document_access.granted_by IS NULL
          OR EXCLUDED.granted_by = (SELECT d.created_by FROM documents d WHERE d.id = EXCLUDED.document_id)
        THEN EXCLUDED.granted_by
        ELSE document_access.granted_by
    END,
    grant_reason = EXCLUDED.grant_reason,
    batch_id     = EXCLUDED.batch_id
RETURNING *;

-- GrantMadeBy says who made one grant, so a revoke can tell whether the
-- caller may take it back: an editor removes only their own (adr/0020).
-- Locked, so the answer holds until the grant is gone.
-- name: GrantMadeBy :one
SELECT granted_by FROM document_access
WHERE document_id = $1 AND principal_type = $2 AND principal_id = $3
FOR UPDATE;

-- name: RevokeAccess :execrows
DELETE FROM document_access
WHERE document_id = $1 AND principal_type = $2 AND principal_id = $3;

-- GrantsForDocument populates DocumentFacts.Grants for the permission policy.
-- name: GrantsForDocument :many
SELECT principal_type, principal_id, permission
FROM document_access
WHERE document_id = $1;

-- GrantsForDocuments batches the above across many documents, so listing N
-- documents costs two queries rather than N+1.
-- name: GrantsForDocuments :many
SELECT document_id, principal_type, principal_id, permission
FROM document_access
WHERE document_id = ANY(sqlc.arg(document_ids)::uuid[]);

-- ListDocumentAccess is the "who can see this, and why" view.
-- name: ListDocumentAccess :many
SELECT a.*, u.email AS principal_email, u.name AS principal_name, g.slug AS group_slug, g.name AS group_name,
       ag.slug AS agent_slug
FROM document_access a
LEFT JOIN users  u ON a.principal_type = 'user'  AND u.id = a.principal_id
LEFT JOIN groups g ON a.principal_type = 'group' AND g.id = a.principal_id
LEFT JOIN agents ag ON a.principal_type = 'user' AND ag.user_id = a.principal_id
WHERE a.document_id = $1
ORDER BY a.created_at;

-- OwnedDocumentsSharedWith answers "what have I given this person?": the
-- live documents the principal can open through a grant -- made to them, or
-- to a group they are in, Everyone included -- one row per grant, so a
-- document reached two ways says both. The asker's own documents, and the
-- ones whose grant they made as an editor (adr/0020), which is why it
-- discloses nothing: they could list each one's access.
-- name: OwnedDocumentsSharedWith :many
SELECT d.id, d.space, d.path, d.slug, d.title,
       a.principal_type, a.principal_id, a.permission, a.grant_reason, a.created_at,
       g.slug AS group_slug
FROM document_access a
JOIN documents d ON d.id = a.document_id
LEFT JOIN groups g ON a.principal_type = 'group' AND g.id = a.principal_id
WHERE (d.created_by = sqlc.arg(owner_id) OR a.granted_by = sqlc.arg(owner_id))
  AND d.deleted_at IS NULL
  AND (sqlc.arg(space)::text = '' OR d.space::text = sqlc.arg(space)::text)
  AND (sqlc.arg(folder)::text = ''
       OR d.path = sqlc.arg(folder)::text OR d.path LIKE sqlc.arg(folder)::text || '/%')
  AND ((a.principal_type = sqlc.arg(principal_type)::principal_type
        AND a.principal_id = sqlc.arg(principal_id)::uuid)
       OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[])))
ORDER BY d.space, d.path, d.slug, a.principal_type
LIMIT sqlc.arg(row_limit);

-- name: RecordAccessEvent :exec
INSERT INTO access_events (
    id, document_id, principal_type, principal_id, permission,
    action, actor_id, grant_reason, batch_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- RecentGrantsForUser answers "what was I given access to recently?".
--
-- document_access alone cannot: it holds current state, so a revoked grant
-- leaves no row and a re-grant overwrites its timestamp. The EXISTS clause
-- filters out access since revoked -- announcing access that no longer exists
-- would be worse than saying nothing.
--
-- Newest grant first, and the limit is applied only after keeping each
-- document's latest grant. DISTINCT ON has to sort by document to do that,
-- and ids are time-ordered, so limiting in that order would keep the oldest
-- documents and drop the newest grants.
-- name: RecentGrantsForUser :many
SELECT latest.document_id, latest.permission, latest.granted_by_actor, latest.created_at,
       latest.grant_reason, latest.batch_id,
       latest.title, latest.space, latest.path, latest.slug
FROM (
    SELECT DISTINCT ON (e.document_id)
           e.document_id, e.permission, e.granted_by_actor, e.created_at,
           e.grant_reason, e.batch_id,
           d.title, d.space, d.path, d.slug
    FROM (
        SELECT ae.document_id, ae.permission, ae.actor_id AS granted_by_actor,
               ae.created_at, ae.grant_reason, ae.batch_id
        FROM access_events ae
        WHERE ae.principal_type = 'user'
          AND ae.principal_id = sqlc.arg(user_id)
          AND ae.action = 'granted'
          AND ae.created_at > sqlc.arg(since)
    ) e
    JOIN documents d ON d.id = e.document_id
    WHERE d.deleted_at IS NULL
      AND EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = e.document_id
            AND a.principal_type = 'user'
            AND a.principal_id = sqlc.arg(user_id)
      )
    ORDER BY e.document_id, e.created_at DESC
) latest
ORDER BY latest.created_at DESC, latest.document_id
LIMIT sqlc.arg(row_limit);

-- name: RecordShareDecision :exec
INSERT INTO share_suggestion_decisions (
    id, document_id, principal_type, principal_id, decided_by, status
) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (document_id, principal_type, principal_id)
DO UPDATE SET status = EXCLUDED.status, decided_by = EXCLUDED.decided_by;
