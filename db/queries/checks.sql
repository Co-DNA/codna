-- A wiki page's check (docs/adr/0056): marks people, agents and scripts
-- make, read back to say where a page stands. See internal/check.

-- name: AddDocumentCheck :one
INSERT INTO document_checks (
    id, document_id, state, by_user_id, by_automation_id, via, version, until, until_zone, reason
) VALUES (
    sqlc.arg(id), sqlc.arg(document_id), sqlc.arg(state), sqlc.narg(by_user_id),
    sqlc.narg(by_automation_id), sqlc.narg(via), sqlc.arg(version), sqlc.narg(until),
    sqlc.narg(until_zone), sqlc.narg(reason)
)
RETURNING *;

-- CurrentDocumentChecks is what it takes to say where some pages stand: each
-- page's latest base ('checked' or 'unchecked') and every mark after it, by
-- seq. A page with no marks has no rows.
-- name: CurrentDocumentChecks :many
SELECT c.id, c.seq, c.document_id, c.state, c.by_user_id, c.by_automation_id, c.via,
       c.version, c.until, c.until_zone, c.reason, c.created_at, c.expired_notified_at,
       COALESCE(u.name, '') AS by_name, COALESCE(u.email, '') AS by_email,
       COALESCE(ag.slug, '') AS by_agent, COALESCE(a.name, '') AS by_automation
FROM document_checks c
LEFT JOIN users u ON u.id = c.by_user_id
LEFT JOIN agents ag ON ag.user_id = c.by_user_id
LEFT JOIN automations a ON a.id = c.by_automation_id
WHERE c.document_id = ANY(sqlc.arg(document_ids)::uuid[])
  AND c.seq >= COALESCE((
      SELECT max(b.seq) FROM document_checks b
      WHERE b.document_id = c.document_id AND b.state IN ('checked', 'unchecked')
  ), 0)
ORDER BY c.document_id, c.seq;

-- DocumentCheckHistory is a page's marks, newest first.
-- name: DocumentCheckHistory :many
SELECT c.id, c.seq, c.document_id, c.state, c.by_user_id, c.by_automation_id, c.via,
       c.version, c.until, c.until_zone, c.reason, c.created_at, c.expired_notified_at,
       COALESCE(u.name, '') AS by_name, COALESCE(u.email, '') AS by_email,
       COALESCE(ag.slug, '') AS by_agent, COALESCE(a.name, '') AS by_automation
FROM document_checks c
LEFT JOIN users u ON u.id = c.by_user_id
LEFT JOIN agents ag ON ag.user_id = c.by_user_id
LEFT JOIN automations a ON a.id = c.by_automation_id
WHERE c.document_id = sqlc.arg(document_id)
ORDER BY c.seq DESC
LIMIT sqlc.arg(row_limit);

-- DocumentCheckState is where one page stands at a time, as
-- codna_check_state says it.
-- name: DocumentCheckState :one
SELECT codna_check_state(sqlc.arg(document_id)::uuid, sqlc.arg(at)::timestamptz)::text AS state;

-- DueDocumentChecks is the checks that ran out by a time, have not been told,
-- and are still their live page's base: what the hourly run handles.
-- name: DueDocumentChecks :many
SELECT c.id, c.document_id
FROM document_checks c
JOIN documents d ON d.id = c.document_id AND d.deleted_at IS NULL
WHERE c.state = 'checked' AND c.until IS NOT NULL AND c.until <= sqlc.arg(at)::timestamptz
  AND c.expired_notified_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM document_checks b
      WHERE b.document_id = c.document_id AND b.state IN ('checked', 'unchecked') AND b.seq > c.seq
  )
ORDER BY c.until
LIMIT sqlc.arg(row_limit);

-- ClaimExpiredDocumentCheck records that a check's running out was handled,
-- once: a second claim changes no row.
-- name: ClaimExpiredDocumentCheck :execrows
UPDATE document_checks SET expired_notified_at = now()
WHERE id = $1 AND expired_notified_at IS NULL;

-- CountDocumentChecksSince is how many marks one account made since a time:
-- the rate limit.
-- name: CountDocumentChecksSince :one
SELECT count(*)::int FROM document_checks
WHERE by_user_id = sqlc.arg(by_user_id) AND created_at > sqlc.arg(since);
