-- Usage counts: how an instance is used, never what anyone read or wrote.
-- Every report query takes an origin day and counts from it in buckets of
-- seven days, bucket 0 starting on the origin: with a Monday for the origin
-- the buckets are calendar weeks, and with six days ago there is one, the
-- last seven days. Days are UTC.

-- RecordUsage adds one to a person's count for the day, and moves when it last
-- happened.
-- name: RecordUsage :exec
INSERT INTO usage_daily (day, user_id, activity, tool, outcome, count, last_at)
VALUES ((sqlc.arg(at)::timestamptz AT TIME ZONE 'UTC')::date, sqlc.arg(user_id),
        sqlc.arg(activity), sqlc.arg(tool), sqlc.arg(outcome), 1, sqlc.arg(at))
ON CONFLICT (day, user_id, activity, tool, outcome)
DO UPDATE SET count = usage_daily.count + 1,
              last_at = greatest(usage_daily.last_at, EXCLUDED.last_at);

-- UsagePeople is how many people did anything in each bucket, and how: wrote
-- (any revision), used the web app, or called a tool. A person counts once
-- per bucket however many ways they used it.
-- name: UsagePeople :many
WITH activity AS (
    SELECT u.day, u.user_id, u.activity AS way
    FROM usage_daily u
    WHERE u.day >= sqlc.arg(origin)::date
    UNION ALL
    SELECT (r.created_at AT TIME ZONE 'UTC')::date, r.author_id, 'write'
    FROM document_revisions r
    WHERE r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
      AND r.author_id IS NOT NULL
)
SELECT ((a.day - sqlc.arg(origin)::date) / 7)::int AS bucket,
       count(DISTINCT a.user_id)::bigint AS active,
       count(DISTINCT a.user_id) FILTER (WHERE a.way = 'write')::bigint AS writing,
       count(DISTINCT a.user_id) FILTER (WHERE a.way IN ('web', 'sign_in'))::bigint AS on_web,
       count(DISTINCT a.user_id) FILTER (WHERE a.way = 'mcp')::bigint AS with_agents
FROM activity a
JOIN users p ON p.id = a.user_id AND p.kind = 'person'
GROUP BY 1
ORDER BY 1;

-- UsagePages is what was written in each bucket, by space: pages created,
-- pages edited (each once however often it was saved), the saves, and the
-- pages written at all, created or edited, each once. An edit
-- is a revision that changed what a page says or is called, its tags or its
-- status; a move, a delete or a restore is none of those. A page is counted
-- in the space it is in now.
-- name: UsagePages :many
SELECT ((((r.created_at AT TIME ZONE 'UTC')::date) - sqlc.arg(origin)::date) / 7)::int AS bucket,
       d.space,
       count(*) FILTER (WHERE r.change_kind = 'create')::bigint AS created,
       count(DISTINCT r.document_id) FILTER (WHERE r.change_kind IN ('content', 'rename', 'tags', 'status'))::bigint AS edited,
       count(*) FILTER (WHERE r.change_kind IN ('content', 'rename', 'tags', 'status'))::bigint AS edits,
       count(DISTINCT r.document_id) FILTER (WHERE r.change_kind IN ('create', 'content', 'rename', 'tags', 'status'))::bigint AS written
FROM document_revisions r
JOIN documents d ON d.id = r.document_id
JOIN users p ON p.id = r.author_id AND p.kind = 'person'
WHERE r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
GROUP BY 1, 2
ORDER BY 1, 2;

-- UsageCounts is the counted activity in each bucket: sign-ins, and tool
-- calls by tool and outcome.
-- name: UsageCounts :many
SELECT ((u.day - sqlc.arg(origin)::date) / 7)::int AS bucket,
       u.activity, u.tool, u.outcome, sum(u.count)::bigint AS total
FROM usage_daily u
JOIN users p ON p.id = u.user_id AND p.kind = 'person'
WHERE u.day >= sqlc.arg(origin)::date
  AND u.activity IN ('sign_in', 'mcp')
GROUP BY 1, 2, 3, 4
ORDER BY 1, 2, 3, 4;

-- UsageByPerson is every person and what they did since the origin.
-- name: UsageByPerson :many
SELECT p.id, p.email, p.name, p.is_active,
       (SELECT coalesce(sum(u.count), 0) FROM usage_daily u
         WHERE u.user_id = p.id AND u.activity = 'sign_in' AND u.day >= sqlc.arg(origin)::date)::bigint AS sign_ins,
       (SELECT count(DISTINCT u.day) FROM usage_daily u
         WHERE u.user_id = p.id AND u.activity IN ('web', 'sign_in') AND u.day >= sqlc.arg(origin)::date)::bigint AS web_days,
       (SELECT count(*) FROM document_revisions r
         WHERE r.author_id = p.id AND r.change_kind = 'create'
           AND r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC')::bigint AS pages_created,
       (SELECT count(DISTINCT r.document_id) FROM document_revisions r
         WHERE r.author_id = p.id AND r.change_kind IN ('content', 'rename', 'tags', 'status')
           AND r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC')::bigint AS pages_edited,
       (SELECT count(*) FROM document_revisions r
         WHERE r.author_id = p.id AND r.change_kind IN ('content', 'rename', 'tags', 'status')
           AND r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC')::bigint AS edits,
       (SELECT count(DISTINCT r.document_id) FROM document_revisions r
         WHERE r.author_id = p.id AND r.change_kind IN ('create', 'content', 'rename', 'tags', 'status')
           AND r.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC')::bigint AS pages_written
FROM users p
WHERE p.kind = 'person'
ORDER BY p.name, p.email;

-- UsageLastActive is when each person was last seen doing anything, however
-- long ago: anything counted here, a revision, or the identity provider
-- vouching for them, which every agent request and every sign-in through it
-- does, so it reaches back before counting began. Nobody seen, no row.
-- name: UsageLastActive :many
SELECT seen.user_id, max(seen.at)::timestamptz AS last_active_at
FROM (
    SELECT u.user_id, u.last_at AS at FROM usage_daily u
    UNION ALL
    SELECT r.author_id, r.created_at FROM document_revisions r WHERE r.author_id IS NOT NULL
    UNION ALL
    SELECT i.user_id, i.last_seen_at FROM identities i WHERE i.last_seen_at IS NOT NULL
) seen
GROUP BY seen.user_id;

-- LastAgentCall is when an agent last called a tool for this person, however
-- the call ended: a refusal was still their agent, signed in and connected.
-- No call counted, no row.
-- name: LastAgentCall :one
SELECT u.last_at
FROM usage_daily u
WHERE u.user_id = sqlc.arg(user_id) AND u.activity = 'mcp'
ORDER BY u.day DESC, u.last_at DESC
LIMIT 1;

-- UsageToolsByPerson is each person's tool calls since the origin, by tool
-- and outcome.
-- name: UsageToolsByPerson :many
SELECT u.user_id, u.tool, u.outcome, sum(u.count)::bigint AS calls
FROM usage_daily u
WHERE u.activity = 'mcp' AND u.day >= sqlc.arg(origin)::date
GROUP BY 1, 2, 3
ORDER BY 1, 2, 3;

-- Questions put to people (adr/0045), for management: how many were put in
-- each bucket, never what they said.
-- name: UsageQuestionsPut :many
SELECT ((((q.created_at AT TIME ZONE 'UTC')::date) - sqlc.arg(origin)::date) / 7)::int AS bucket,
       count(*)::bigint AS put
FROM questions q
WHERE q.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
GROUP BY 1
ORDER BY 1;

-- How many ended in each bucket, by how they ended, and for the answered
-- the median time from being put to being answered.
-- name: UsageQuestionsEnded :many
SELECT ((((q.ended_at AT TIME ZONE 'UTC')::date) - sqlc.arg(origin)::date) / 7)::int AS bucket,
       q.status,
       count(*)::bigint AS ended,
       (percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM q.ended_at - q.created_at)))::float8 AS median_seconds
FROM questions q
WHERE q.ended_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
  AND q.status <> 'waiting'
GROUP BY 1, 2
ORDER BY 1, 2;

-- Who put the most questions since the origin: people, their automations
-- counted with them, and agent accounts.
-- name: UsageQuestionAskers :many
SELECT u.id, u.email, u.name, COALESCE(a.slug, '') AS agent,
       count(*)::bigint AS put,
       count(*) FILTER (WHERE q.automation_id IS NOT NULL)::bigint AS by_automations
FROM questions q
JOIN users u ON u.id = q.asked_by
LEFT JOIN agents a ON a.user_id = u.id
WHERE q.created_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
GROUP BY u.id, u.email, u.name, a.slug
ORDER BY put DESC, u.name
LIMIT 10;

-- Who answered the most since the origin, and how quickly, by median.
-- name: UsageQuestionAnswerers :many
SELECT u.id, u.email, u.name,
       count(*)::bigint AS answered,
       (percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM q.ended_at - q.created_at)))::float8 AS median_seconds
FROM questions q
JOIN users u ON u.id = q.ended_by
WHERE q.status = 'answered'
  AND q.ended_at >= (sqlc.arg(origin)::date)::timestamp AT TIME ZONE 'UTC'
GROUP BY u.id, u.email, u.name
ORDER BY answered DESC, u.name
LIMIT 10;
