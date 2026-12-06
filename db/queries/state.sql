-- What a dashboard keeps of what people change in it. See docs/adr/0042.

-- name: DocumentState :many
SELECT s.key, s.value, s.changed_by, s.changed_at, u.name AS changed_by_name
FROM document_state s
LEFT JOIN users u ON u.id = s.changed_by
WHERE s.document_id = $1
ORDER BY s.key;

-- One writer at a time for a page's state, so the size of all of it is
-- counted with nobody else adding to it. Held to the end of the transaction.
-- name: LockDocumentState :exec
SELECT pg_advisory_xact_lock(hashtextextended('document_state:' || sqlc.arg(document_id)::uuid::text, 0));

-- One key set to a value.
-- name: RememberDocumentState :exec
INSERT INTO document_state (document_id, key, value, changed_by, changed_at)
VALUES (sqlc.arg(document_id), sqlc.arg(key), sqlc.arg(value)::jsonb, sqlc.narg(changed_by), now())
ON CONFLICT (document_id, key) DO UPDATE
SET value = EXCLUDED.value, changed_by = EXCLUDED.changed_by, changed_at = EXCLUDED.changed_at;

-- A number added to a key, by the database, so two people counting at once
-- both count. A key that holds no number counts from 0.
-- name: AddDocumentState :one
INSERT INTO document_state (document_id, key, value, changed_by, changed_at)
VALUES (sqlc.arg(document_id), sqlc.arg(key), to_jsonb(CAST(sqlc.arg(by)::float8 AS numeric)), sqlc.narg(changed_by), now())
ON CONFLICT (document_id, key) DO UPDATE
SET value = to_jsonb(
        CASE WHEN jsonb_typeof(document_state.value) = 'number'
             THEN (document_state.value #>> '{}')::numeric ELSE 0 END + CAST(sqlc.arg(by)::float8 AS numeric)),
    changed_by = EXCLUDED.changed_by, changed_at = EXCLUDED.changed_at
RETURNING value;

-- One key taken out, or, with no key, all of them.
-- name: ForgetDocumentState :execrows
DELETE FROM document_state
WHERE document_id = sqlc.arg(document_id)
  AND (sqlc.narg(key)::text IS NULL OR key = sqlc.narg(key)::text);

-- How much a page keeps, as text, and under how many keys.
-- name: DocumentStateSize :one
SELECT COALESCE(sum(octet_length(key) + octet_length(value::text)), 0)::bigint AS bytes, count(*) AS keys
FROM document_state
WHERE document_id = $1;
