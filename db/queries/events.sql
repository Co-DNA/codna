-- The transactional outbox. AppendEvent is called inside the same transaction
-- as the change it describes, which is what stops Postgres and Typesense from
-- silently diverging. See ADR 0009.

-- name: AppendEvent :one
INSERT INTO events (
    id, event_type, subject_type, subject_id, document_id,
    actor_id, revision_id, payload
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- ClaimEvents takes a batch for processing.
--
-- Two mechanisms, doing different jobs. SKIP LOCKED stops two replicas racing
-- on the same row *during* this statement. The claimed_at lease stops the
-- second replica picking the row up again *after* this statement commits --
-- which it otherwise would, because the row stays unprocessed for as long as
-- the first worker takes to handle it. SKIP LOCKED alone is not a queue.
--
-- An expired lease means the worker holding it died, so the event returns to
-- the pool. That is what makes delivery at-least-once rather than at-most-once.
-- The ORDER BY on the outer select is load-bearing. UPDATE ... RETURNING makes
-- no guarantee about row order -- the ORDER BY inside the subquery only picks
-- *which* rows to claim, not the order they come back -- so without the
-- wrapping CTE a batch arrives shuffled and consumers see a delete before the
-- create it followed.
--
-- This orders a batch, not the world: with several workers running, one may
-- still finish a later event before another finishes an earlier one. Consumers
-- that must not care about order should derive state from the database rather
-- than from the event payload, which is what the indexer and link resolver do.
-- name: ClaimEvents :many
WITH claimed AS (
    UPDATE events SET
        attempts   = attempts + 1,
        claimed_at = now(),
        claimed_by = sqlc.arg(worker_id)
    WHERE id IN (
        SELECT id FROM events
        WHERE processed_at IS NULL
          AND attempts < sqlc.arg(max_attempts)::int
          AND (claimed_at IS NULL OR claimed_at < now() - sqlc.arg(lease)::interval)
          AND (retry_at IS NULL OR retry_at <= now())
        ORDER BY created_at
        FOR UPDATE SKIP LOCKED
        LIMIT sqlc.arg(batch_size)
    )
    RETURNING *
)
SELECT * FROM claimed ORDER BY created_at, id;

-- name: MarkEventProcessed :exec
UPDATE events SET processed_at = now(), last_error = NULL, claimed_at = NULL WHERE id = $1;

-- A failed event waits before its next attempt, and keeps the consumers that
-- handled it so the retry does not run them twice.
-- name: MarkEventFailed :exec
UPDATE events SET
    last_error = sqlc.arg(last_error),
    claimed_at = NULL,
    retry_at   = now() + sqlc.arg(retry_after)::interval,
    handled_by = coalesce(sqlc.arg(handled_by)::text[], '{}')
WHERE id = sqlc.arg(id);

-- name: CountUnprocessedEvents :one
SELECT count(*) FROM events WHERE processed_at IS NULL;

-- DeadLetteredEvents are events that exhausted their attempts. They are kept,
-- not dropped: an event that never processed means the index or a notification
-- is missing, and that needs to be visible rather than silently lost.
-- name: DeadLetteredEvents :many
SELECT * FROM events
WHERE processed_at IS NULL AND attempts >= sqlc.arg(max_attempts)::int
ORDER BY created_at
LIMIT sqlc.arg(row_limit);

-- name: DeleteProcessedEventsBefore :execrows
DELETE FROM events WHERE processed_at IS NOT NULL AND processed_at < $1;

-- Every document an event has touched since a full reindex began, or that an
-- event still waits to touch. The live worker kept indexing through the alias
-- while the rebuild ran -- into the collection it was about to replace -- so
-- these are what the rebuilt collection may have missed.
-- name: DocumentsTouchedSince :many
SELECT DISTINCT document_id FROM events
WHERE document_id IS NOT NULL
  AND (processed_at IS NULL OR processed_at >= sqlc.arg(since));
