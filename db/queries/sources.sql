-- The connections whose data a page holds (docs/adr/0038). A page is read
-- only by those who may see each one's data: codna_hidden_documents in SQL, and
-- domain.Source.Sees for the policy.

-- MarkSources marks a page an automation wrote with every connection whose
-- data the write may hold: those the run read or was started by, those its
-- automation carries in its state, and those of the pages it was given.
-- name: MarkSources :exec
INSERT INTO document_sources (document_id, connection_id, owner_id)
SELECT sqlc.arg(document_id)::uuid, m.connection_id, m.owner_id
FROM (
    SELECT c.id AS connection_id, c.owner_id
    FROM connections c
    WHERE c.id = ANY(sqlc.arg(connection_ids)::uuid[])
    UNION
    SELECT s.connection_id, s.owner_id
    FROM automation_sources s
    WHERE s.automation_id = sqlc.narg(automation_id)::uuid
    UNION
    SELECT s.connection_id, s.owner_id
    FROM document_sources s
    WHERE s.document_id = ANY(sqlc.arg(page_ids)::uuid[])
) m
ON CONFLICT DO NOTHING;

-- CarrySources marks an automation with the connections whose data a run of
-- it had, which it may keep in its state for later runs.
-- name: CarrySources :exec
INSERT INTO automation_sources (automation_id, connection_id, owner_id)
SELECT sqlc.arg(automation_id)::uuid, m.connection_id, m.owner_id
FROM (
    SELECT c.id AS connection_id, c.owner_id
    FROM connections c
    WHERE c.id = ANY(sqlc.arg(connection_ids)::uuid[])
    UNION
    SELECT s.connection_id, s.owner_id
    FROM document_sources s
    WHERE s.document_id = ANY(sqlc.arg(page_ids)::uuid[])
) m
ON CONFLICT DO NOTHING;

-- An automation's state cleared, it carries nothing.
-- name: ClearCarriedSources :exec
DELETE FROM automation_sources WHERE automation_id = $1;

-- SourcesForDocuments are each page's marks, with the connection as it is
-- now: live_id is NULL once it was removed, and then marked_owner says whose
-- it was.
-- name: SourcesForDocuments :many
SELECT s.document_id, s.connection_id, s.owner_id AS marked_owner,
       c.id AS live_id, c.owner_id AS live_owner, c.name AS connection_name,
       u.email AS owner_email
FROM document_sources s
LEFT JOIN connections c ON c.id = s.connection_id
LEFT JOIN users u ON u.id = CASE WHEN c.id IS NULL THEN s.owner_id ELSE c.owner_id END
WHERE s.document_id = ANY(sqlc.arg(document_ids)::uuid[])
ORDER BY s.document_id, s.created_at;

-- SourceGrants are who the connections are shared with, to see their data
-- or to use them.
-- name: SourceGrants :many
SELECT connection_id, principal_type, principal_id
FROM connection_access
WHERE connection_id = ANY(sqlc.arg(connection_ids)::uuid[]);

-- PagesHoldingData counts the live pages holding a connection's data, for its
-- owner before they remove it.
-- name: PagesHoldingData :one
SELECT count(DISTINCT s.document_id)::bigint
FROM document_sources s
JOIN documents d ON d.id = s.document_id AND d.deleted_at IS NULL
WHERE s.connection_id = $1;
