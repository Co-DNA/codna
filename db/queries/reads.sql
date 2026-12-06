-- What AI tools read and edited (docs/adr/0033).

-- NoteMCPClient keeps what an AI tool said it was when it connected, by the
-- OAuth client its token came from.
-- name: NoteMCPClient :exec
INSERT INTO mcp_clients (client_id, name, version, first_seen, last_seen)
VALUES (sqlc.arg(client_id), sqlc.arg(name), sqlc.arg(version), sqlc.arg(at)::timestamptz, sqlc.arg(at)::timestamptz)
ON CONFLICT (client_id)
DO UPDATE SET name = EXCLUDED.name, version = EXCLUDED.version, last_seen = EXCLUDED.last_seen;

-- name: MCPClientName :one
SELECT name FROM mcp_clients WHERE client_id = $1;

-- name: RecordDocumentRead :exec
INSERT INTO document_reads (document_id, user_id, via, day, count, last_at)
VALUES (sqlc.arg(document_id), sqlc.arg(user_id), sqlc.arg(via),
        (sqlc.arg(at)::timestamptz AT TIME ZONE 'UTC')::date, 1, sqlc.arg(at)::timestamptz)
ON CONFLICT (document_id, user_id, via, day)
DO UPDATE SET count = document_reads.count + 1, last_at = EXCLUDED.last_at;

-- DocumentReadsByTool is what read a page since a day, by tool and without
-- anyone's name: how often, and for how many people.
-- name: DocumentReadsByTool :many
SELECT via, sum(count)::bigint AS reads, count(DISTINCT user_id)::bigint AS people,
       max(last_at)::timestamptz AS last_at
FROM document_reads
WHERE document_id = $1 AND day >= sqlc.arg(since)::date
GROUP BY via
ORDER BY sum(count) DESC, via;

-- DocumentReadsByPerson says who each tool read a page for, for an instance
-- that has chosen to show that (reads.names).
-- name: DocumentReadsByPerson :many
SELECT r.via, u.id AS user_id, u.name, u.email,
       sum(r.count)::bigint AS reads, max(r.last_at)::timestamptz AS last_at
FROM document_reads r
JOIN users u ON u.id = r.user_id
WHERE r.document_id = $1 AND r.day >= sqlc.arg(since)::date
GROUP BY r.via, u.id, u.name, u.email
ORDER BY max(r.last_at) DESC;

-- MyDocumentReads is one person's own reads of a page, a row per tool and day.
-- name: MyDocumentReads :many
SELECT via, day, count, last_at
FROM document_reads
WHERE document_id = $1 AND user_id = $2 AND day >= sqlc.arg(since)::date
ORDER BY last_at DESC;

-- MyAIReads is what one person's AI tools opened since a day, a row per
-- tool and page.
-- name: MyAIReads :many
SELECT r.via, d.id, d.space, d.path, d.slug, d.title,
       sum(r.count)::bigint AS reads, max(r.last_at)::timestamptz AS last_at
FROM document_reads r
JOIN documents d ON d.id = r.document_id AND d.deleted_at IS NULL
WHERE r.user_id = $1 AND r.day >= sqlc.arg(since)::date
GROUP BY r.via, d.id, d.space, d.path, d.slug, d.title
ORDER BY max(r.last_at) DESC
LIMIT 200;

-- MyAIEdits is what one person's AI tools changed since a time: a row per
-- tool and page, with how many versions.
-- name: MyAIEdits :many
SELECT r.via, d.id, d.space, d.path, d.slug, d.title,
       count(*)::bigint AS versions, max(r.created_at)::timestamptz AS last_at
FROM document_revisions r
JOIN documents d ON d.id = r.document_id AND d.deleted_at IS NULL
WHERE r.author_id = $1 AND r.via LIKE 'mcp:%' AND r.created_at >= sqlc.arg(since)::timestamptz
GROUP BY r.via, d.id, d.space, d.path, d.slug, d.title
ORDER BY max(r.created_at) DESC
LIMIT 200;

-- DocumentAgentReads is which agent accounts read a page since a day, each
-- by its own name, since an agent is a member, not a person (adr/0021).
-- name: DocumentAgentReads :many
SELECT a.user_id AS agent_id, a.slug, COALESCE(u.name, a.slug) AS name,
       sum(r.count)::bigint AS reads, max(r.last_at)::timestamptz AS last_at
FROM agent_reads r
JOIN agents a ON a.user_id = r.agent_id AND a.deleted_at IS NULL
LEFT JOIN users u ON u.id = a.user_id
WHERE r.document_id = $1 AND r.day >= sqlc.arg(since)::date
GROUP BY a.user_id, a.slug, u.name
ORDER BY sum(r.count) DESC;

-- Whether a page helped the AI tools that used it (docs/adr/0057).

-- RecordDocumentFeedback keeps one verdict per person, tool, page and day:
-- a later one that day replaces the earlier.
-- name: RecordDocumentFeedback :exec
INSERT INTO document_feedback (document_id, user_id, via, day, verdict, note, version, at)
VALUES (sqlc.arg(document_id), sqlc.arg(user_id), sqlc.arg(via),
        (sqlc.arg(at)::timestamptz AT TIME ZONE 'UTC')::date, sqlc.arg(verdict), sqlc.narg(note),
        sqlc.arg(version), sqlc.arg(at)::timestamptz)
ON CONFLICT (document_id, user_id, via, day)
DO UPDATE SET verdict = EXCLUDED.verdict, note = EXCLUDED.note, version = EXCLUDED.version, at = EXCLUDED.at;

-- DocumentFeedbackByTool is a page's verdicts since a day from people's
-- tools, by tool and without names.
-- name: DocumentFeedbackByTool :many
SELECT via,
       count(*) FILTER (WHERE verdict = 'helped')::bigint AS helped,
       count(*) FILTER (WHERE verdict = 'fell_short')::bigint AS fell_short,
       count(DISTINCT user_id)::bigint AS people,
       max(at)::timestamptz AS last_at
FROM document_feedback
WHERE document_id = sqlc.arg(document_id) AND day >= sqlc.arg(since)::date AND via <> 'agent'
GROUP BY via
ORDER BY count(*) DESC, via;

-- DocumentAgentFeedback is a page's verdicts since a day from agent
-- accounts, each by name.
-- name: DocumentAgentFeedback :many
SELECT a.user_id AS agent_id, a.slug, u.name,
       count(*) FILTER (WHERE f.verdict = 'helped')::bigint AS helped,
       count(*) FILTER (WHERE f.verdict = 'fell_short')::bigint AS fell_short,
       max(f.at)::timestamptz AS last_at
FROM document_feedback f
JOIN agents a ON a.user_id = f.user_id
JOIN users u ON u.id = f.user_id
WHERE f.document_id = sqlc.arg(document_id) AND f.day >= sqlc.arg(since)::date AND f.via = 'agent'
GROUP BY a.user_id, a.slug, u.name
ORDER BY max(f.at) DESC;

-- DocumentFeedbackNotes is what fell short on a page since a day, newest
-- first, with who said it, for the instance that names people and for
-- agent accounts, which are always named.
-- name: DocumentFeedbackNotes :many
SELECT f.day, f.via, f.note, f.version, f.at, f.user_id,
       COALESCE(u.name, '') AS name, COALESCE(u.email, '') AS email, COALESCE(a.slug, '') AS agent
FROM document_feedback f
JOIN users u ON u.id = f.user_id
LEFT JOIN agents a ON a.user_id = f.user_id
WHERE f.document_id = sqlc.arg(document_id) AND f.day >= sqlc.arg(since)::date AND f.verdict = 'fell_short'
ORDER BY f.at DESC
LIMIT sqlc.arg(row_limit);

-- MyDocumentFeedback is the caller's own tools' verdicts on a page since a
-- day.
-- name: MyDocumentFeedback :many
SELECT day, via, verdict, note, version, at
FROM document_feedback
WHERE document_id = sqlc.arg(document_id) AND user_id = sqlc.arg(user_id) AND day >= sqlc.arg(since)::date
ORDER BY at DESC;

-- DocumentFeedbackTotals is how many verdicts of each a page had since a
-- day: get_document's feedback line.
-- name: DocumentFeedbackTotals :one
SELECT count(*) FILTER (WHERE verdict = 'helped')::bigint AS helped,
       count(*) FILTER (WHERE verdict = 'fell_short')::bigint AS fell_short
FROM document_feedback
WHERE document_id = sqlc.arg(document_id) AND day >= sqlc.arg(since)::date;

-- CountDocumentFeedbackSince is how many verdicts one account gave since a
-- time: the rate limit.
-- name: CountDocumentFeedbackSince :one
SELECT count(*)::int FROM document_feedback
WHERE user_id = sqlc.arg(user_id) AND at > sqlc.arg(since);
