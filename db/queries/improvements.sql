-- Trying a change on past work before suggesting it (docs/adr/0053).

-- name: CreateImprovement :one
INSERT INTO improvements (id, kind, agent_id, automation_id, page_id, started_by, note)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: GetImprovement :one
SELECT * FROM improvements WHERE id = $1;

-- name: FinishImprovement :exec
UPDATE improvements SET
    status = sqlc.arg(status), result = sqlc.narg(result), review_id = sqlc.narg(review_id),
    suggestion_id = sqlc.narg(suggestion_id), error = sqlc.narg(error), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'running';

-- An improvement still running after it could have finished was cut off by a
-- restart.
-- name: FailStaleImprovements :execrows
UPDATE improvements SET status = 'failed', error = 'CoDNA restarted before it finished', finished_at = now()
WHERE status = 'running' AND created_at < sqlc.arg(before);

-- name: RunningImprovement :one
SELECT * FROM improvements
WHERE status = 'running' AND (agent_id = sqlc.narg(agent_id) OR automation_id = sqlc.narg(automation_id))
ORDER BY created_at DESC LIMIT 1;

-- The improvements one person started on an agent or an automation, latest
-- first, with what each cost.
-- name: ImprovementsBy :many
SELECT i.*, coalesce((SELECT sum(u.cost_micros) FROM chat_uses u WHERE u.improvement_id = i.id), 0)::bigint AS cost_micros
FROM improvements i
WHERE i.started_by = sqlc.arg(started_by) AND (i.agent_id = sqlc.narg(agent_id) OR i.automation_id = sqlc.narg(automation_id))
ORDER BY i.created_at DESC LIMIT sqlc.arg(row_limit);

-- name: ImprovementCost :one
SELECT coalesce(sum(cost_micros), 0)::bigint FROM chat_uses WHERE improvement_id = $1;

-- name: CreateImproveChatUse :one
INSERT INTO chat_uses (id, person_id, model, purpose, improvement_id) VALUES ($1, $2, $3, 'improve', $4)
RETURNING *;

-- What an agent's asks cost on average lately, to say beforehand what trying
-- a change may cost.
-- name: AgentAskAverage :one
SELECT count(*)::int AS asks, coalesce(avg(cost_micros), 0)::bigint AS cost_micros
FROM chat_uses WHERE agent_id = sqlc.arg(agent_id) AND purpose = 'chat' AND created_at >= sqlc.arg(since) AND cost_micros > 0;

-- An automation's asks that can be made again: done, not previews, and what
-- they were sent still kept (30 days). Only the asks made for who owns it
-- now: one made before a transfer was built from what its last owner could
-- read, and stays theirs.
-- name: AutomationAsksToTry :many
SELECT m.id, m.model, m.prompt, m.documents, m.into_address, m.title, m.automation_name, m.cost_micros, m.document_id, m.created_at,
       m.sources, m.source_pages
FROM model_asks m
JOIN automations a ON a.id = m.automation_id AND a.owner_id = m.owner_id
WHERE m.automation_id = sqlc.arg(automation_id) AND m.status = 'done' AND NOT m.preview AND m.prompt <> ''
ORDER BY m.created_at DESC LIMIT sqlc.arg(row_limit);
