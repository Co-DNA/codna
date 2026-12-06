-- Revisions are full snapshots, not a diff chain: restoring any version is a
-- single row read and exporting history needs no replay. See ADR 0005.

-- name: CreateRevision :one
INSERT INTO document_revisions (
    id, document_id, version, title, path, slug, content, tags,
    frontmatter_extra, change_kind, change_summary, author_id, via, automation_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, sqlc.narg(via), sqlc.narg(automation_id))
RETURNING *;

-- name: ListRevisions :many
SELECT id, document_id, version, title, path, slug, tags, change_kind,
       change_summary, author_id, created_at, via
FROM document_revisions
WHERE document_id = $1
ORDER BY version DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: GetRevision :one
SELECT * FROM document_revisions WHERE document_id = $1 AND version = $2;

-- GetRevisionPair fetches two versions in one round trip, for rendering a diff.
-- name: GetRevisionPair :many
SELECT * FROM document_revisions
WHERE document_id = $1 AND version = ANY(sqlc.arg(versions)::int[])
ORDER BY version;

-- name: LatestRevision :one
SELECT * FROM document_revisions
WHERE document_id = $1
ORDER BY version DESC
LIMIT 1;

-- What keeps a dashboard current (docs/adr/0036): the automation that wrote
-- the page's newest version an automation wrote. refreshed_at is the later of
-- that version and the automation's newest run that went through, since a
-- run that found the numbers unchanged writes no version.
-- name: PageRefresher :one
SELECT a.id AS automation_id, a.name, a.kind, a.enabled, a.owner_id,
       GREATEST(r.created_at, COALESCE(
           (SELECT max(ok.created_at) FROM automation_runs ok
             WHERE ok.automation_id = a.id AND ok.status = 'ok'), r.created_at))::timestamptz AS refreshed_at
FROM document_revisions r
JOIN automations a ON a.id = r.automation_id
WHERE r.document_id = $1 AND r.automation_id IS NOT NULL
ORDER BY r.version DESC
LIMIT 1;
