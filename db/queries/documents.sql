-- name: CreateDocument :one
INSERT INTO documents (
    id, space, path, slug, title, content, frontmatter_extra, tags,
    status, version, content_hash, created_by, updated_by, source_ingestion_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1, $10, $11, $11, $12)
RETURNING *;

-- name: GetDocument :one
SELECT * FROM documents WHERE id = $1;

-- name: GetDocumentByAddress :one
SELECT * FROM documents
WHERE space = $1 AND path = $2 AND slug = $3 AND deleted_at IS NULL;

-- GetDeletedDocumentAfter finds the first document deleted from an address
-- after a moment: the one a link written at that moment was there to see, if
-- the link was read only once the document was gone. See docs/linking.md.
-- name: GetDeletedDocumentAfter :one
SELECT * FROM documents
WHERE space = $1 AND path = $2 AND slug = $3
  AND deleted_at > sqlc.arg(written_at)
ORDER BY deleted_at
LIMIT 1;

-- GetDocumentAtAnyAddress also matches addresses this document used to occupy,
-- so a link written before a move still resolves. See docs/linking.md.
-- name: GetDocumentByHistoricAddress :one
SELECT d.* FROM document_path_history h
JOIN documents d ON d.id = h.document_id
WHERE h.space = $1 AND h.path = $2 AND h.slug = $3
  AND d.deleted_at IS NULL
ORDER BY h.valid_to DESC
LIMIT 1;

-- UpdateDocumentContent bumps the version, which is what makes optimistic
-- concurrency work: the caller passes the version it last read, and a write
-- that lost a race updates no rows rather than silently overwriting.
-- name: UpdateDocumentContent :one
UPDATE documents SET
    title = $2,
    content = $3,
    frontmatter_extra = $4,
    tags = $5,
    status = $6,
    content_hash = $7,
    version = version + 1,
    updated_by = $8,
    updated_at = now()
WHERE id = $1
  AND deleted_at IS NULL
  AND (sqlc.narg(expected_version)::int IS NULL OR version = sqlc.narg(expected_version))
RETURNING *;

-- MoveDocument writes the body as well as the address: a document's relative
-- links are rebased as it moves (docs/linking.md). The version check is what
-- keeps that from overwriting an edit made after the body was read.
-- name: MoveDocument :one
-- The frontmatter is written too: links in it are rebased with the body's.
UPDATE documents SET
    space = $2, path = $3, slug = $4,
    content = $6, content_hash = $7, frontmatter_extra = $9,
    version = version + 1, updated_by = $5, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL AND version = $8
RETURNING *;

-- Deletion bumps the version like any other change, because it writes a
-- revision (change_kind='delete') and revisions are unique per version. It is
-- also true to the model: a tombstone is a state the document moved into, and
-- history should say when and by whom.
-- name: SoftDeleteDocument :one
UPDATE documents SET
    deleted_at = now(), purge_after = now() + sqlc.arg(retention)::interval,
    version = version + 1,
    updated_by = $2, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING *;

-- name: RestoreDocument :one
UPDATE documents SET
    deleted_at = NULL, purge_after = NULL,
    version = version + 1, updated_by = $2, updated_at = now()
WHERE id = $1 AND deleted_at IS NOT NULL
RETURNING *;

-- PurgeableDocuments finds tombstones past their retention window with no
-- inbound link still awaiting a decision. Someone else's unresolved choice
-- keeps the row alive -- purging underneath them would silently remove the
-- option to restore.
-- name: PurgeableDocuments :many
SELECT d.id FROM documents d
WHERE d.deleted_at IS NOT NULL
  AND d.purge_after IS NOT NULL
  AND d.purge_after <= now()
  AND NOT EXISTS (
      SELECT 1 FROM document_links l
      WHERE l.target_id = d.id AND l.state = 'broken'
  )
LIMIT sqlc.arg(row_limit);

-- HardDeleteDocument says whether it deleted the page: one restored since
-- it was found purgeable is left, with everything that is its.
-- name: HardDeleteDocument :execrows
DELETE FROM documents WHERE id = $1 AND deleted_at IS NOT NULL;

-- What a purged page leaves that was only ever its own, to go with it. Read
-- before the page is deleted, while its rows still point at it.

-- PurgedDocumentRecordings is the recordings the page is the transcript of.
-- Each keeps what its speakers sound like (recordings.voiceprints), which
-- goes when the recording does (docs/adr/0067).
-- name: PurgedDocumentRecordings :many
SELECT id FROM recordings WHERE document_id = $1;

-- PurgedDocumentOriginals is the uploads kept whole for the page: the file
-- it was made from, the audio it is the transcript of. One that another page
-- was made from too, that an import still holds, or that another recording
-- uses stays.
-- name: PurgedDocumentOriginals :many
SELECT i.id, i.storage_key FROM ingestions i
WHERE (i.document_id = sqlc.arg(document_id)
       OR i.id = (SELECT d.source_ingestion_id FROM documents d WHERE d.id = sqlc.arg(document_id))
       OR i.id IN (SELECT r.ingestion_id FROM recordings r WHERE r.document_id = sqlc.arg(document_id)))
  AND (i.document_id IS NULL OR i.document_id = sqlc.arg(document_id))
  AND NOT EXISTS (SELECT 1 FROM documents d
                  WHERE d.source_ingestion_id = i.id AND d.id <> sqlc.arg(document_id))
  AND NOT EXISTS (SELECT 1 FROM recordings r
                  WHERE r.ingestion_id = i.id AND r.document_id IS DISTINCT FROM sqlc.arg(document_id))
  AND NOT EXISTS (SELECT 1 FROM imports m WHERE m.ingestion_id = i.id);

-- PurgedRecordingKeys is what recordings still hold in storage beside their
-- original: pieces not yet put together, a meeting's tracks.
-- name: PurgedRecordingKeys :many
SELECT storage_key FROM recording_pieces WHERE recording_id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT storage_key FROM recording_tracks WHERE recording_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: DeleteRecordingsByID :execrows
DELETE FROM recordings WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: DeleteIngestionsByID :execrows
DELETE FROM ingestions WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- ListVisibleDocuments applies the same visibility rule as the search index:
-- what the actor created, plus what has been granted to them or to a group
-- they belong to. Nobody sees everything.
-- name: ListVisibleDocuments :many
SELECT * FROM documents d
-- Tombstones are excluded unless asked for. Export with --include-deleted
-- asks for everything; the restore listing (only_deleted) asks for tombstones
-- alone. Everywhere else, surfacing deleted documents would be the opposite
-- of what deleting them meant.
WHERE (sqlc.arg(include_deleted)::bool OR d.deleted_at IS NULL)
  AND (NOT sqlc.arg(only_deleted)::bool OR d.deleted_at IS NOT NULL)
  AND (
      d.created_by = sqlc.arg(actor_id)
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = d.id
            AND (
                (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
             OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
            )
      )
  )
  -- and every connection's data it holds is theirs to see (adr/0038)
  AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
  AND (sqlc.narg(space)::space IS NULL OR d.space = sqlc.narg(space))
  -- A path names a folder: that folder and everything beneath it, never a
  -- sibling that happens to share a prefix ("engineering-old"). With
  -- path_exact, the folder itself and nothing beneath.
  AND (sqlc.narg(path_prefix)::text IS NULL
       OR d.path = sqlc.narg(path_prefix)::text
       OR (NOT sqlc.arg(path_exact)::bool AND d.path LIKE sqlc.narg(path_prefix)::text || '/%'))
  AND (sqlc.narg(status)::document_status IS NULL OR d.status = sqlc.narg(status))
  AND (cardinality(sqlc.arg(tags)::text[]) = 0 OR d.tags @> sqlc.arg(tags)::text[])
  -- Where a page's check stands (adr/0056): checked, expired, outdated or
  -- unchecked, now.
  AND (sqlc.narg(check_state)::text IS NULL OR codna_check_state(d.id, now()) = sqlc.narg(check_state)::text)
  -- Whose saving a page stands as: whoever saved it last, or made it when no
  -- one has since. The skills a caller is told to follow are asked for by it
  -- (adr/0022), here and not after the limit, so pages saved by anyone else
  -- cannot crowd them out of the list.
  AND (sqlc.narg(saved_by)::uuid[] IS NULL
       OR coalesce(d.updated_by, d.created_by) = ANY(sqlc.narg(saved_by)::uuid[]))
ORDER BY
  CASE WHEN sqlc.arg(sort_by)::text = 'title' THEN lower(d.title) END ASC,
  d.updated_at DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- FoldersUnder is every folder at or beneath one that holds a live document:
-- what a search "in a folder" filters on exactly, since the index cannot tell
-- a folder from a prefix (ops would match ops-old). Paths are slugs joined by
-- slashes, so they hold no LIKE wildcards.
-- name: FoldersUnder :many
SELECT DISTINCT path FROM documents
WHERE deleted_at IS NULL
  AND (path = sqlc.arg(folder)::text OR path LIKE sqlc.arg(folder)::text || '/%')
ORDER BY path;

-- FolderChildren lists the immediate subfolders of a folder in one space, each
-- with how many visible documents it holds at any depth. Folders are not
-- stored; they are what the paths of visible documents imply, so a folder
-- holding nothing the actor may see does not exist for them.
-- name: FolderChildren :many
WITH beneath AS (
    SELECT CASE WHEN sqlc.arg(parent)::text = '' THEN d.path
                ELSE substr(d.path, length(sqlc.arg(parent)::text) + 2) END AS rest
    FROM documents d
    WHERE d.deleted_at IS NULL
      AND d.space = sqlc.arg(space)
      AND (sqlc.arg(parent)::text = '' OR d.path LIKE sqlc.arg(parent)::text || '/%')
      AND (
          d.created_by = sqlc.arg(actor_id)
          OR EXISTS (
              SELECT 1 FROM document_access a
              WHERE a.document_id = d.id
                AND (
                    (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
                 OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
                )
          )
      )
      AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
)
SELECT split_part(rest, '/', 1)::text            AS name,
       count(*)::bigint                          AS documents,
       bool_or(position('/' in rest) > 0)::bool  AS has_folders
FROM beneath
WHERE rest <> ''
GROUP BY 1
ORDER BY 1;

-- AllFolders lists every folder in one space at once, each with how many
-- visible documents it holds at any depth: the same folders and counts
-- FolderChildren gives level by level, under the same visibility rule. A
-- document in "a/b/c" implies "a" and "a/b" as well, so each path is cut at
-- every depth. Ordered segment by segment, which puts each folder straight
-- after its parent ("codna", "codna/adr", "codna-old") and before anything
-- beneath it, so a limit leaves no folder listed without its parent.
-- name: AllFolders :many
WITH visible AS (
    SELECT string_to_array(d.path, '/') AS parts, count(*) AS n
    FROM documents d
    WHERE d.deleted_at IS NULL
      AND d.space = sqlc.arg(space)
      AND d.path <> ''
      AND (
          d.created_by = sqlc.arg(actor_id)
          OR EXISTS (
              SELECT 1 FROM document_access a
              WHERE a.document_id = d.id
                AND (
                    (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
                 OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
                )
          )
      )
      AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
    GROUP BY d.path
),
folders AS (
    SELECT v.parts[1:depth] AS parts, sum(v.n) AS n
    FROM visible v, generate_series(1, cardinality(v.parts)) AS depth
    GROUP BY 1
)
SELECT array_to_string(parts, '/')::text AS path,
       n::bigint                         AS documents
FROM folders
ORDER BY parts
LIMIT sqlc.arg(row_limit);

-- ShareableDocumentsByTag finds the tagged pages one person may share: their
-- own, and those they hold a write grant on, directly or through a group
-- (adr/0020). Only those, so a share by tag never reports the rest.
-- name: ShareableDocumentsByTag :many
SELECT d.* FROM documents d
WHERE d.tags @> sqlc.arg(tags)::text[]
  AND d.deleted_at IS NULL
  AND d.status = 'active'
  AND (d.created_by = sqlc.arg(actor_id)
       OR EXISTS (
           SELECT 1 FROM document_access a
           WHERE a.document_id = d.id AND a.permission = 'write'
             AND ((a.principal_type = 'user' AND a.principal_id = sqlc.arg(actor_id))
               OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[])))))
  AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
ORDER BY d.updated_at DESC;

-- DocumentPathSpaces is where a document was before each of its moves, so
-- a version saved before one says the space it was saved in.
-- name: DocumentPathSpaces :many
SELECT space, valid_from, valid_to FROM document_path_history
WHERE document_id = $1
ORDER BY valid_from;

-- name: RecordPathHistory :exec
INSERT INTO document_path_history (id, document_id, space, path, slug, valid_from, revision_id)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- Pages every live document for a full reindex. Keyset pagination on the
-- primary key rather than OFFSET, so a large knowledge base does not get
-- quadratically slower as the rebuild progresses.
-- name: DocumentsForIndex :many
SELECT * FROM documents
WHERE deleted_at IS NULL AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(row_limit);

-- What the read policy needs of a page of search hits, and nothing more: a
-- hit already carries its title and snippet from the index, and confirming
-- it must not mean reading every body again.
-- name: DocumentFactsByIDs :many
SELECT id, space, status, created_by, deleted_at, quarantined_at
FROM documents
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CreateIngestion :one
INSERT INTO ingestions (id, user_id, filename, mime_type, byte_size, storage_key, source, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'processing')
RETURNING *;

-- name: MarkIngestionReady :exec
UPDATE ingestions SET status = 'ready', document_id = $2, error = NULL, updated_at = now()
WHERE id = $1;

-- The original is deliberately not removed on failure: a conversion that
-- choked must not cost somebody the file they already handed over.
-- name: MarkIngestionFailed :exec
UPDATE ingestions SET status = 'failed', error = $2, updated_at = now() WHERE id = $1;

-- The document is joined in because the answer to "where did my upload go?"
-- is an address, not a uuid, and a failed ingestion has no document at all --
-- which is the case worth reporting and the one a documents-only query cannot
-- see.
-- name: GetIngestion :one
SELECT * FROM ingestions WHERE id = $1;

-- A recording's transcription is joined in too: an ingestion of a recording
-- is 'processing' for as long as the transcript takes, and how far it has
-- got is what the uploader is asking.
-- name: ListIngestions :many
SELECT i.*, d.space, d.path, d.slug,
       r.status AS recording_status, r.progress AS recording_progress
FROM ingestions i
LEFT JOIN documents d ON d.id = i.document_id
LEFT JOIN recordings r ON r.ingestion_id = i.id
WHERE i.user_id = $1
ORDER BY i.created_at DESC
LIMIT sqlc.arg(row_limit);

-- Every document in a space, for `codna export --all` on the host and nothing
-- else: the one read that is not filtered by who is asking. Keyset pagination
-- on the primary key.
-- name: AllDocumentsInSpace :many
SELECT * FROM documents
WHERE space = sqlc.arg(space)
  AND (sqlc.arg(include_deleted)::bool OR deleted_at IS NULL)
  AND id > sqlc.arg(after)
ORDER BY id
LIMIT sqlc.arg(row_limit);
