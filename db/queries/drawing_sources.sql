-- The data pages a drawing's publisher named for it. See docs/adr/0042.

-- name: DrawingSources :many
SELECT name, document_id FROM drawing_sources WHERE attachment_id = $1 ORDER BY name;

-- name: ForgetDrawingSources :exec
DELETE FROM drawing_sources WHERE attachment_id = $1;

-- name: NameDrawingSource :exec
INSERT INTO drawing_sources (attachment_id, name, document_id)
VALUES ($1, $2, $3)
ON CONFLICT (attachment_id, name) DO UPDATE SET document_id = EXCLUDED.document_id;

-- A publisher's other drawings of the page name nothing any more: what they
-- named for the drawing they publish now is all they name there. A name
-- taken back stays taken back if the page is pointed at an older drawing.
-- name: ForgetOtherDrawingSources :exec
DELETE FROM drawing_sources
WHERE attachment_id IN (
    SELECT a.id FROM attachments a
    WHERE a.document_id = sqlc.arg(document_id)
      AND a.created_by = sqlc.arg(created_by)
      AND a.id <> sqlc.arg(keep)
);
