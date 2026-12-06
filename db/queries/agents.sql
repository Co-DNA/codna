-- Agents (docs/adr/0021). Every lookup an outside value can reach says
-- kind = 'agent', as the people queries say kind = 'person': an agent is
-- never found as a person, nor a person as an agent.

-- CreateAgentUser makes the users row an agent is, with an address that can
-- never receive mail (.invalid is reserved): the column is required, and
-- nothing is ever sent to an agent.
-- name: CreateAgentUser :one
INSERT INTO users (id, email, name, kind)
VALUES ($1, $2, $3, 'agent')
RETURNING *;

-- name: CreateAgent :one
INSERT INTO agents (user_id, slug, description)
VALUES ($1, $2, $3)
RETURNING *;

-- GetAgent finds a live agent by id or by slug. An agent has one identity,
-- its service account; when it last used it is when it last called CoDNA.
-- name: GetAgent :one
SELECT a.user_id, a.slug, a.description, a.created_at, u.name, u.is_active,
       i.subject, i.last_seen_at AS last_used_at
FROM agents a
JOIN users u ON u.id = a.user_id AND u.kind = 'agent'
LEFT JOIN identities i ON i.user_id = a.user_id
WHERE a.deleted_at IS NULL
  AND (a.user_id = sqlc.narg(id)::uuid OR a.slug = sqlc.narg(slug)::text);

-- name: ListAgents :many
SELECT a.user_id, a.slug, a.description, a.created_at, u.name, u.is_active,
       i.subject, i.last_seen_at AS last_used_at
FROM agents a
JOIN users u ON u.id = a.user_id AND u.kind = 'agent'
LEFT JOIN identities i ON i.user_id = a.user_id
WHERE a.deleted_at IS NULL
ORDER BY u.name, a.slug;

-- LinkAgentIdentity records an agent's service account when the agent is
-- made. Unlike a person's first sign-in, it has not been used yet.
-- name: LinkAgentIdentity :exec
INSERT INTO identities (id, user_id, issuer, subject)
VALUES ($1, $2, $3, $4);

-- name: UpdateAgentDescription :exec
UPDATE agents SET description = $2 WHERE user_id = $1 AND deleted_at IS NULL;

-- name: UpdateAgentName :exec
UPDATE users SET name = $2, updated_at = now() WHERE id = $1 AND kind = 'agent';

-- name: SetAgentActive :exec
UPDATE users SET is_active = $2, updated_at = now() WHERE id = $1 AND kind = 'agent';

-- DeleteAgent ends an agent: the row stays, its identity goes, so the
-- service account can never sign in as it again.
-- name: DeleteAgent :exec
UPDATE agents SET deleted_at = now() WHERE user_id = $1 AND deleted_at IS NULL;

-- name: UnlinkIdentities :execrows
DELETE FROM identities WHERE user_id = $1;

-- GetAgentByIdentity resolves a service account's subject to the agent it was
-- linked to when the agent was made. Never on first sight: an agent's
-- identity is written by CreateAgent, nowhere else.
-- name: GetAgentByIdentity :one
SELECT u.* FROM identities i
JOIN users u ON u.id = i.user_id AND u.kind = 'agent'
JOIN agents a ON a.user_id = u.id AND a.deleted_at IS NULL
WHERE i.issuer = $1 AND i.subject = $2;

-- name: SubjectLinked :one
SELECT EXISTS (SELECT 1 FROM identities WHERE issuer = $1 AND subject = $2);

-- name: AgentResponsible :many
SELECT r.agent_id, u.id, u.email, u.name
FROM agent_responsible r
JOIN users u ON u.id = r.user_id AND u.kind = 'person'
WHERE r.agent_id = ANY(sqlc.arg(agent_ids)::uuid[])
ORDER BY u.name, u.email;

-- name: AddAgentResponsible :exec
INSERT INTO agent_responsible (agent_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: RemoveAgentResponsible :execrows
DELETE FROM agent_responsible WHERE agent_id = $1 AND user_id = $2;

-- IsAgentResponsible says whether someone answers for a live agent, which is
-- what lets them share with it.
-- name: IsAgentResponsible :one
SELECT EXISTS (
    SELECT 1 FROM agent_responsible r
    JOIN agents a ON a.user_id = r.agent_id AND a.deleted_at IS NULL
    WHERE r.agent_id = $1 AND r.user_id = $2
);

-- AgentsResponsibleFor is the agents a person answers for: the ones they can
-- name in a share.
-- name: AgentsResponsibleFor :many
SELECT a.user_id, a.slug, a.description, u.name, u.is_active
FROM agent_responsible r
JOIN agents a ON a.user_id = r.agent_id AND a.deleted_at IS NULL
JOIN users u ON u.id = a.user_id AND u.kind = 'agent'
WHERE r.user_id = $1
ORDER BY u.name, a.slug;

-- GetAgentBySlug resolves agent:<slug> in a share, active or not: a share
-- with a disabled agent is still a share someone may want to make.
-- name: GetAgentBySlug :one
SELECT a.user_id, a.slug, u.name, u.is_active
FROM agents a
JOIN users u ON u.id = a.user_id AND u.kind = 'agent'
WHERE a.slug = $1 AND a.deleted_at IS NULL;

-- name: AgentSlugsByIDs :many
SELECT user_id, slug FROM agents WHERE user_id = ANY(sqlc.arg(ids)::uuid[]);

-- AgentIDsResponsibleFor feeds Actor.StewardOf: the live agents a person
-- answers for, whose pages they stand in as creator of.
-- name: AgentIDsResponsibleFor :many
SELECT r.agent_id FROM agent_responsible r
JOIN agents a ON a.user_id = r.agent_id AND a.deleted_at IS NULL
WHERE r.user_id = $1
ORDER BY 1;

-- AgentKnowledge is every live page shared with an agent, and who shared it.
-- name: AgentKnowledge :many
SELECT d.id, d.space, d.path, d.slug, d.title,
       a.permission, a.grant_reason, a.created_at AS granted_at,
       g.id AS granted_by_id, g.name AS granted_by_name, g.email AS granted_by_email
FROM document_access a
JOIN documents d ON d.id = a.document_id AND d.deleted_at IS NULL
LEFT JOIN users g ON g.id = a.granted_by
WHERE a.principal_type = 'user' AND a.principal_id = $1
ORDER BY a.created_at DESC
LIMIT sqlc.arg(row_limit);

-- AgentPages is what an agent wrote and has not been deleted.
-- name: AgentPages :many
SELECT id, space, path, slug, title, updated_at
FROM documents
WHERE created_by = $1 AND deleted_at IS NULL
ORDER BY updated_at DESC
LIMIT sqlc.arg(row_limit);

-- name: RecordAgentRead :exec
INSERT INTO agent_reads (agent_id, document_id, day, count, last_at)
VALUES ($1, $2, (sqlc.arg(at)::timestamptz AT TIME ZONE 'UTC')::date, 1, sqlc.arg(at)::timestamptz)
ON CONFLICT (agent_id, document_id, day)
DO UPDATE SET count = agent_reads.count + 1, last_at = EXCLUDED.last_at;

-- AgentReads is what an agent opened lately, a row per page: how often, and
-- when last. A page deleted since drops out with its rows.
-- name: AgentReads :many
SELECT d.id, d.space, d.path, d.slug, d.title,
       sum(r.count)::bigint AS count, max(r.last_at)::timestamptz AS last_at
FROM agent_reads r
JOIN documents d ON d.id = r.document_id AND d.deleted_at IS NULL
WHERE r.agent_id = $1 AND r.day >= sqlc.arg(since)::date
GROUP BY d.id, d.space, d.path, d.slug, d.title
ORDER BY max(r.last_at) DESC
LIMIT sqlc.arg(row_limit);

-- AgentToolCounts is how an agent used its tools, by day, from the usage
-- counts every call already writes.
-- name: AgentToolCounts :many
SELECT day, tool, sum(count)::bigint AS count
FROM usage_daily
WHERE user_id = $1 AND activity = 'mcp' AND day >= sqlc.arg(since)::date
GROUP BY day, tool
ORDER BY day DESC, tool;

-- name: RecordAgentView :exec
INSERT INTO agent_views (agent_id, viewer_id, hour, requests, last_at)
VALUES ($1, $2, date_trunc('hour', sqlc.arg(at)::timestamptz), 1, sqlc.arg(at)::timestamptz)
ON CONFLICT (agent_id, viewer_id, hour)
DO UPDATE SET requests = agent_views.requests + 1, last_at = EXCLUDED.last_at;

-- AgentViews is who looked through an agent's eyes lately.
-- name: AgentViews :many
SELECT u.id, u.name, u.email, max(v.last_at)::timestamptz AS last_at, sum(v.requests)::bigint AS requests
FROM agent_views v
JOIN users u ON u.id = v.viewer_id
WHERE v.agent_id = $1 AND v.hour >= sqlc.arg(since)::timestamptz
GROUP BY u.id, u.name, u.email
ORDER BY max(v.last_at) DESC;

-- DeleteAgentActivityBefore keeps what an agent read and who viewed as it,
-- and what people's AI tools read (docs/adr/0033), for a window, then lets
-- it go.
-- name: DeleteAgentActivityBefore :one
WITH reads AS (DELETE FROM agent_reads WHERE day < sqlc.arg(before)::date RETURNING 1),
     views AS (DELETE FROM agent_views WHERE hour < sqlc.arg(before)::timestamptz RETURNING 1),
     tools AS (DELETE FROM document_reads WHERE day < sqlc.arg(before)::date RETURNING 1),
     -- and what they said of the pages they used (docs/adr/0057)
     said AS (DELETE FROM document_feedback WHERE day < sqlc.arg(before)::date RETURNING 1),
     -- and what they could not find (docs/adr/0058): reports, then gaps
     -- nobody reported for as long
     asked AS (DELETE FROM gap_reports WHERE day < sqlc.arg(before)::date RETURNING 1),
     gaps AS (DELETE FROM knowledge_gaps WHERE last_at < sqlc.arg(before)::timestamptz RETURNING 1)
SELECT ((SELECT count(*) FROM reads) + (SELECT count(*) FROM views) + (SELECT count(*) FROM tools)
        + (SELECT count(*) FROM said) + (SELECT count(*) FROM asked) + (SELECT count(*) FROM gaps))::bigint AS deleted;
