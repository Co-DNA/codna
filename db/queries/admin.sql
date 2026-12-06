-- Operational counts for GET /api/admin/status, and the few writes an
-- operator needs that no ordinary user does.

-- name: CountDocumentsBySpace :many
SELECT space,
       count(*) FILTER (WHERE deleted_at IS NULL)::bigint     AS live,
       count(*) FILTER (WHERE deleted_at IS NOT NULL)::bigint AS tombstoned
FROM documents
GROUP BY space;

-- People only: management is not an account anyone holds.
-- name: CountUsers :one
SELECT count(*) FILTER (WHERE is_active)::bigint     AS active,
       count(*) FILTER (WHERE NOT is_active)::bigint AS inactive
FROM users
WHERE kind = 'person';

-- Groups someone made; Everyone is built in.
-- name: CountGroups :one
SELECT count(*) FROM groups WHERE kind = 'custom';

-- name: CountAutomations :one
SELECT count(*) FILTER (WHERE enabled)::bigint     AS enabled,
       count(*) FILTER (WHERE NOT enabled)::bigint AS disabled
FROM automations;

-- name: CountFailedIngestions :one
SELECT count(*) FROM ingestions WHERE status = 'failed';

-- Storage as the sum of what was ingested, rather than by walking the blob
-- directory: it is one indexed read, and it is the same answer on an
-- object-store driver where there is no directory to walk.
-- name: SumIngestedBytes :one
SELECT coalesce(sum(byte_size), 0)::bigint FROM ingestions WHERE status <> 'failed';

-- name: CountDeadLetteredEvents :one
SELECT count(*) FROM events
WHERE processed_at IS NULL AND attempts >= sqlc.arg(max_attempts)::int;

-- RetryEvent puts a dead-lettered event back in front of the worker. The
-- claim is cleared too: a lease left behind by the crash that dead-lettered
-- it would otherwise hide the event until the lease expired.
-- name: RetryEvent :execrows
UPDATE events
SET attempts = 0, last_error = NULL, claimed_at = NULL, claimed_by = NULL, retry_at = NULL
WHERE id = $1 AND processed_at IS NULL;
