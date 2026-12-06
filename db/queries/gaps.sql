-- What AI tools could not find (docs/adr/0058). See internal/gap.

-- name: SeesFolder :one
SELECT codna_sees_folder(sqlc.arg(actor_id)::uuid, sqlc.arg(group_ids)::uuid[], sqlc.arg(space)::text, sqlc.arg(path)::text)::boolean AS sees;

-- UpsertGap makes a folder's gap on a topic, or finds it: a later report
-- moves its last time on, and opens it again if it was closed.
-- name: UpsertGap :one
INSERT INTO knowledge_gaps (id, space, path, topic, topic_key, first_at, last_at)
VALUES (sqlc.arg(id), sqlc.arg(space), sqlc.arg(path), sqlc.arg(topic), sqlc.arg(topic_key), sqlc.arg(at), sqlc.arg(at))
ON CONFLICT (space, path, topic_key) DO UPDATE SET
    last_at = EXCLUDED.last_at,
    status = 'open', answer_id = NULL, reason = NULL, closed_by = NULL, closed_at = NULL
RETURNING id, (xmax <> 0)::boolean AS existed, status;

-- name: GetGap :one
SELECT * FROM knowledge_gaps WHERE id = $1;

-- name: AddGapReport :exec
INSERT INTO gap_reports (gap_id, user_id, via, day, at)
VALUES (sqlc.arg(gap_id), sqlc.arg(user_id), sqlc.arg(via), (sqlc.arg(at)::timestamptz AT TIME ZONE 'UTC')::date, sqlc.arg(at))
ON CONFLICT (gap_id, user_id, via, day) DO NOTHING;

-- VisibleGaps is the gaps an actor may see: in folders where they can read
-- a live page, at or beneath a folder when one is given, of one status or
-- any. With how many reports, from how many people, and by which tools.
-- name: VisibleGaps :many
SELECT g.id, g.space, g.path, g.topic, g.status, g.answer_id, g.reason, g.closed_by, g.closed_at, g.first_at, g.last_at,
       COALESCE(c.name, '') AS closed_by_name,
       (SELECT count(*) FROM gap_reports r WHERE r.gap_id = g.id)::bigint AS reports,
       (SELECT count(DISTINCT r.user_id) FROM gap_reports r WHERE r.gap_id = g.id)::bigint AS people,
       COALESCE((SELECT array_agg(DISTINCT r.via ORDER BY r.via) FROM gap_reports r WHERE r.gap_id = g.id), '{}')::text[] AS vias
FROM knowledge_gaps g
LEFT JOIN users c ON c.id = g.closed_by
WHERE (sqlc.narg(path)::text IS NULL OR g.path = sqlc.narg(path)::text OR g.path LIKE sqlc.narg(path)::text || '/%')
  AND (sqlc.narg(status)::text IS NULL OR g.status = sqlc.narg(status)::text)
  AND codna_sees_folder(sqlc.arg(actor_id)::uuid, sqlc.arg(group_ids)::uuid[], g.space, g.path)
ORDER BY (g.status = 'open') DESC, g.last_at DESC
LIMIT sqlc.arg(row_limit);

-- name: CloseGap :one
UPDATE knowledge_gaps SET status = sqlc.arg(status), answer_id = sqlc.narg(answer_id), reason = sqlc.narg(reason),
       closed_by = sqlc.arg(closed_by), closed_at = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- CountGapReportsSince is how many gaps one account reported since a time:
-- the rate limit.
-- name: CountGapReportsSince :one
SELECT count(*)::int FROM gap_reports
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(since);

-- name: GapByTopic :one
SELECT * FROM knowledge_gaps WHERE space = $1 AND path = $2 AND topic_key = $3;
