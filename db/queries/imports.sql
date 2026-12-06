-- Imports of export archives. See docs/ingestion.md#imports.

-- name: CreateImport :one
INSERT INTO imports (id, user_id, ingestion_id, format, space, path, total)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetImport :one
SELECT * FROM imports WHERE id = $1;

-- name: ListImports :many
SELECT * FROM imports
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);

-- ClaimImport takes the oldest import waiting for a worker: one queued, or one
-- whose worker stopped renewing its lease, which means it died. SKIP LOCKED
-- keeps two replicas from taking the same one; the lease keeps the second from
-- taking it again once the first has.
-- name: ClaimImport :one
UPDATE imports SET
    status      = 'running',
    worker_id   = sqlc.arg(worker_id),
    lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int),
    attempts    = attempts + 1,
    started_at  = coalesce(started_at, now()),
    updated_at  = now()
WHERE id = (
    SELECT id FROM imports
    WHERE (status = 'queued' OR (status = 'running' AND lease_until < now()))
      AND attempts < sqlc.arg(max_attempts)::int
    ORDER BY created_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- RenewImport extends the lease and records progress. No row back means the
-- lease was lost -- another worker has the import -- and this one must stop.
-- name: RenewImport :execrows
UPDATE imports SET
    lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int),
    done = sqlc.arg(done), total = sqlc.arg(total), updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id) AND status = 'running';

-- name: FinishImport :execrows
UPDATE imports SET
    status = sqlc.arg(status), report = sqlc.arg(report), error = sqlc.narg(error),
    done = sqlc.arg(done), total = sqlc.arg(total),
    lease_until = NULL, finished_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id) AND status = 'running';

-- FailAbandonedImports gives up on imports whose workers kept dying: they ran
-- out of attempts and nobody holds them.
-- name: FailAbandonedImports :many
UPDATE imports SET
    status = 'failed', lease_until = NULL, finished_at = now(), updated_at = now(),
    error = 'The import stopped part-way too many times. The pages it wrote are kept; importing the same archive into the same folder again picks up where it left off.'
WHERE status = 'running' AND lease_until < now() AND attempts >= sqlc.arg(max_attempts)::int
RETURNING id, ingestion_id;

-- name: RecordImportPage :exec
INSERT INTO import_pages (import_id, source_key, document_id)
VALUES ($1, $2, $3)
ON CONFLICT (import_id, source_key) DO UPDATE SET document_id = EXCLUDED.document_id;

-- ImportedPages is what earlier imports into a folder made of each page, so a
-- re-import updates them rather than making second copies. Only this person's
-- imports count: another person importing into the same folder has pages of
-- their own. The import running now is included, so one that restarts finds
-- the pages it already wrote. The latest import to name a page wins.
-- name: ImportedPages :many
SELECT DISTINCT ON (p.source_key)
    p.source_key, d.id, d.space, d.path, d.slug, d.deleted_at
FROM import_pages p
JOIN imports i ON i.id = p.import_id
JOIN documents d ON d.id = p.document_id
WHERE i.user_id = sqlc.arg(user_id) AND i.space = sqlc.arg(space) AND i.path = sqlc.arg(path)
ORDER BY p.source_key, i.created_at DESC;

-- AddressesInFolder lists every live document's address in a folder and
-- beneath it, whoever owns it: addresses are unique across everyone, so a new
-- page must not be planned onto one somebody else's private page holds.
-- name: AddressesInFolder :many
SELECT id, path, slug FROM documents
WHERE space = sqlc.arg(space) AND deleted_at IS NULL
  AND (sqlc.arg(path)::text = '' OR path = sqlc.arg(path)::text OR path LIKE sqlc.arg(path)::text || '/%');

-- ReviseRawDocument writes a new version of a raw document from a newer copy
-- of its source. Only ingestion calls it: raw is never edited, and a re-import
-- is the source changing, not anyone editing it (docs/adr/0016).
-- name: ReviseRawDocument :one
UPDATE documents SET
    title = $2, content = $3, frontmatter_extra = $4, content_hash = $5,
    source_ingestion_id = $6, version = version + 1, updated_by = $7, updated_at = now()
WHERE id = $1 AND space = 'raw' AND deleted_at IS NULL AND version = sqlc.arg(expected_version)
RETURNING *;

-- ActiveImportsInFolder counts this person's imports into a folder that have
-- not finished: two at once would each plan the same new pages.
-- name: ActiveImportsInFolder :one
SELECT count(*) FROM imports
WHERE user_id = $1 AND space = $2 AND path = $3 AND status IN ('queued','running');
