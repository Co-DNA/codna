-- Comments on a page (docs/adr/0048): threads on a quoted passage, or on the
-- whole page, that anyone who can read the page reads and writes. See
-- internal/comment.

-- name: CreateCommentThread :one
INSERT INTO comment_threads (
    id, document_id, quote, prefix, suffix, base_version, anchor_version, anchor_at, opened_by
) VALUES (
    sqlc.arg(id), sqlc.arg(document_id), sqlc.narg(quote), sqlc.arg(prefix), sqlc.arg(suffix),
    sqlc.arg(base_version), sqlc.arg(base_version), sqlc.narg(anchor_at), sqlc.narg(opened_by)
)
RETURNING *;

-- name: CreateComment :one
INSERT INTO comments (id, thread_id, author_id, body, via)
VALUES (sqlc.arg(id), sqlc.arg(thread_id), sqlc.narg(author_id), sqlc.arg(body), sqlc.narg(via))
RETURNING *;

-- name: AddCommentMention :exec
INSERT INTO comment_mentions (comment_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: GetCommentThread :one
SELECT * FROM comment_threads WHERE id = $1;

-- name: GetComment :one
SELECT * FROM comments WHERE id = $1;

-- CommentThreadsForDocument is a page's threads, open first, then by when
-- they were opened. Resolved ones only when asked for.
-- name: CommentThreadsForDocument :many
SELECT t.*,
       COALESCE(u.name, '') AS opener_name, COALESCE(u.email, '') AS opener_email,
       COALESCE(ag.slug, '') AS opener_agent,
       COALESCE(r.name, '') AS resolver_name
FROM comment_threads t
LEFT JOIN users u ON u.id = t.opened_by
LEFT JOIN agents ag ON ag.user_id = t.opened_by
LEFT JOIN users r ON r.id = t.resolved_by
WHERE t.document_id = sqlc.arg(document_id)
  AND (t.status = 'open' OR sqlc.arg(include_resolved)::boolean)
ORDER BY (t.status = 'open') DESC, t.created_at
LIMIT 500;

-- CommentsInThreads is the comments of some threads, oldest first.
-- name: CommentsInThreads :many
SELECT c.*,
       COALESCE(u.name, '') AS author_name, COALESCE(u.email, '') AS author_email,
       COALESCE(ag.slug, '') AS author_agent
FROM comments c
LEFT JOIN users u ON u.id = c.author_id
LEFT JOIN agents ag ON ag.user_id = c.author_id
WHERE c.thread_id = ANY(sqlc.arg(thread_ids)::uuid[])
ORDER BY c.created_at, c.id;

-- name: CountOpenCommentThreads :one
SELECT count(*)::int FROM comment_threads WHERE document_id = $1 AND status = 'open';

-- How many threads on a page are resolved, so a list of the open ones can
-- still offer them.
-- name: CountResolvedCommentThreads :one
SELECT count(*)::int FROM comment_threads WHERE document_id = $1 AND status = 'resolved';

-- name: CountCommentsInThread :one
SELECT count(*)::int FROM comments WHERE thread_id = $1;

-- CountCommentsSince is how many comments one author wrote since a time:
-- the rate limits.
-- name: CountCommentsSince :one
SELECT count(*)::int FROM comments
WHERE author_id = sqlc.arg(author_id) AND created_at > sqlc.arg(since);

-- name: TouchCommentThread :exec
UPDATE comment_threads SET updated_at = now() WHERE id = $1;

-- SetCommentThreadAnchor records where a thread's quote was found in a
-- newer version, or that it was not (anchor_at NULL). An older version never
-- overwrites a newer one.
-- name: SetCommentThreadAnchor :exec
UPDATE comment_threads SET anchor_version = sqlc.arg(anchor_version), anchor_at = sqlc.narg(anchor_at)
WHERE id = sqlc.arg(id) AND anchor_version < sqlc.arg(anchor_version);

-- name: ResolveCommentThread :one
UPDATE comment_threads SET status = 'resolved', resolved_by = sqlc.narg(resolved_by), resolved_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND status = 'open'
RETURNING *;

-- name: ReopenCommentThread :one
UPDATE comment_threads SET status = 'open', resolved_by = NULL, resolved_at = NULL, updated_at = now()
WHERE id = sqlc.arg(id) AND status = 'resolved'
RETURNING *;

-- name: DeleteCommentThread :exec
DELETE FROM comment_threads WHERE id = $1;

-- name: UpdateCommentBody :one
UPDATE comments SET body = sqlc.arg(body), edited_at = now()
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING *;

-- MarkCommentDeleted keeps a thread's first comment as "deleted" while
-- replies follow it.
-- name: MarkCommentDeleted :exec
UPDATE comments SET body = '', deleted_at = now() WHERE id = $1;

-- name: DeleteComment :exec
DELETE FROM comments WHERE id = $1;

-- CommentsMentioning is the comments that mentioned a person, newest first,
-- on pages not deleted. Whether they may still read each page is asked
-- afterwards, as the person.
-- name: CommentsMentioning :many
SELECT c.id AS comment_id, c.thread_id, t.document_id, c.created_at
FROM comment_mentions m
JOIN comments c ON c.id = m.comment_id AND c.deleted_at IS NULL
JOIN comment_threads t ON t.id = c.thread_id
JOIN documents d ON d.id = t.document_id AND d.deleted_at IS NULL
WHERE m.user_id = sqlc.arg(user_id)
  AND (t.status = 'open' OR NOT sqlc.arg(open_only)::boolean)
ORDER BY c.created_at DESC
LIMIT sqlc.arg(row_limit);

-- ThreadsAnsweredFor is the open threads a person opened that someone else
-- replied to, most recently answered first.
-- name: ThreadsAnsweredFor :many
SELECT t.id AS thread_id, t.document_id, max(c.created_at)::timestamptz AS answered_at
FROM comment_threads t
JOIN comments c ON c.thread_id = t.id AND c.author_id IS DISTINCT FROM t.opened_by AND c.deleted_at IS NULL
JOIN documents d ON d.id = t.document_id AND d.deleted_at IS NULL
WHERE t.opened_by = sqlc.arg(user_id) AND t.status = 'open'
GROUP BY t.id, t.document_id
ORDER BY answered_at DESC
LIMIT sqlc.arg(row_limit);

-- name: CommentThreadsByID :many
SELECT t.*,
       COALESCE(u.name, '') AS opener_name, COALESCE(u.email, '') AS opener_email,
       COALESCE(ag.slug, '') AS opener_agent,
       COALESCE(r.name, '') AS resolver_name
FROM comment_threads t
LEFT JOIN users u ON u.id = t.opened_by
LEFT JOIN agents ag ON ag.user_id = t.opened_by
LEFT JOIN users r ON r.id = t.resolved_by
WHERE t.id = ANY(sqlc.arg(ids)::uuid[]);
