-- Files that belong to a page. See docs/adr/0015.

-- name: CreateAttachment :one
INSERT INTO attachments (id, document_id, name, mime_type, byte_size, sha256, storage_key, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: GetAttachment :one
SELECT * FROM attachments WHERE document_id = $1 AND name = $2;

-- AttachmentBySHA finds the file a page already holds with these bytes, so
-- uploading the same screenshot twice stores it once.
-- name: AttachmentBySHA :one
SELECT * FROM attachments WHERE document_id = $1 AND sha256 = $2
ORDER BY created_at
LIMIT 1;

-- AttachmentNamesLike lists the names a page uses that start with a stem, for
-- choosing a name that is free.
-- name: AttachmentNamesLike :many
SELECT name FROM attachments
WHERE document_id = $1 AND starts_with(name, sqlc.arg(stem)::text);

-- name: AttachmentsForDocument :many
SELECT * FROM attachments WHERE document_id = $1 ORDER BY name;

-- name: AttachmentNamesForDocuments :many
SELECT document_id, name FROM attachments
WHERE document_id = ANY(sqlc.arg(document_ids)::uuid[])
ORDER BY document_id, name;

-- AttachmentKeysForDocument is what purging a page must delete from storage,
-- collected before its rows cascade away.
-- name: AttachmentKeysForDocument :many
SELECT storage_key FROM attachments WHERE document_id = $1;

-- MarkReferencedAttachments records, for files not yet seen named, the ones a
-- revision of their page now names. A file once named is kept for as long as
-- its page, so it is never looked for again.
-- name: MarkReferencedAttachments :execrows
UPDATE attachments a SET referenced_at = now()
WHERE a.referenced_at IS NULL
  AND EXISTS (
      SELECT 1 FROM document_revisions r
      WHERE r.document_id = a.document_id
        AND strpos(r.content, '.files/' || a.name) > 0
  );

-- DeleteUnreferencedAttachments removes files no revision of their page has
-- ever named, uploaded before the cutoff: pasted, then the edit abandoned.
-- It looks again rather than trusting referenced_at alone, so a page saved
-- naming one since MarkReferencedAttachments ran keeps it.
-- name: DeleteUnreferencedAttachments :many
DELETE FROM attachments
WHERE id IN (
    SELECT a.id FROM attachments a
    WHERE a.referenced_at IS NULL AND a.created_at < sqlc.arg(cutoff)::timestamptz
      AND NOT EXISTS (
          SELECT 1 FROM document_revisions r
          WHERE r.document_id = a.document_id
            AND strpos(r.content, '.files/' || a.name) > 0
      )
    ORDER BY a.created_at
    LIMIT sqlc.arg(row_limit)
)
RETURNING storage_key;
