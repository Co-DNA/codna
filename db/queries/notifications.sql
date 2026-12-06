-- name: CreateNotification :one
INSERT INTO notifications (
    id, recipient_id, type, subject_type, subject_id,
    payload, requires_decision, batch_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: ListNotifications :many
SELECT * FROM notifications
WHERE recipient_id = $1
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- PendingDecisions separates work from information: "a document you link to was
-- deleted" needs an answer, "you were given access to 3 documents" does not.
-- Only the first kind should follow someone around.
-- name: PendingDecisions :many
SELECT * FROM notifications
WHERE recipient_id = $1
  AND requires_decision
  AND status IN ('unread', 'read')
ORDER BY created_at DESC;

-- name: MarkNotificationRead :exec
UPDATE notifications SET status = 'read', read_at = now()
WHERE id = $1 AND recipient_id = $2 AND status = 'unread';

-- name: ResolveNotification :exec
UPDATE notifications SET status = 'resolved', resolved_at = now()
WHERE id = $1 AND recipient_id = $2;

-- ResolveNotificationsForSubject clears decisions that answered themselves --
-- restoring a deleted document resolves every "target deleted" notification it
-- raised, without asking anyone to dismiss them one at a time.
-- name: ResolveNotificationsForSubject :execrows
UPDATE notifications SET status = 'resolved', resolved_at = now()
WHERE subject_type = $1 AND subject_id = $2
  AND type = ANY(sqlc.arg(types)::text[])
  AND status IN ('unread', 'read');

-- UnreadNotificationCount is the news half of the inbox badge: what this
-- person has been told and not yet seen. A notification that asks for a
-- decision is not counted here; the decision itself is, once, from the link
-- graph, and counting both would show every moved link twice.
-- name: UnreadNotificationCount :one
SELECT count(*) FROM notifications
WHERE recipient_id = $1 AND status = 'unread' AND NOT requires_decision;

-- MarkAllNotificationsRead clears the news, never a question: a notification
-- asking for a decision stays until the decision is made.
-- name: MarkAllNotificationsRead :execrows
UPDATE notifications SET status = 'read', read_at = now()
WHERE recipient_id = $1 AND status = 'unread' AND NOT requires_decision;
