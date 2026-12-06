-- Asking an agent account (docs/adr/0051).

-- name: GetAgentAsking :one
SELECT * FROM agent_asking WHERE agent_id = $1;

-- name: SetAgentAsking :exec
INSERT INTO agent_asking (agent_id, instructions_id, model) VALUES (sqlc.arg(agent_id), sqlc.narg(instructions_id), sqlc.narg(model))
ON CONFLICT (agent_id) DO UPDATE SET instructions_id = EXCLUDED.instructions_id, model = EXCLUDED.model, updated_at = now();

-- name: SetAgentCap :exec
INSERT INTO agent_asking (agent_id, cap_cents) VALUES (sqlc.arg(agent_id), sqlc.narg(cap_cents))
ON CONFLICT (agent_id) DO UPDATE SET cap_cents = EXCLUDED.cap_cents, updated_at = now();

-- Who may ask an agent: people and groups, named.
-- name: AgentAskers :many
SELECT k.principal_type, k.principal_id, k.granted_at,
    coalesce(u.email, '')::text AS email, coalesce(u.name, g.name, '')::text AS name, coalesce(g.slug, '')::text AS slug
FROM agent_askers k
LEFT JOIN users u ON k.principal_type = 'user' AND u.id = k.principal_id
LEFT JOIN groups g ON k.principal_type = 'group' AND g.id = k.principal_id
WHERE k.agent_id = $1
ORDER BY k.principal_type DESC, coalesce(u.name, g.name, '');

-- name: AddAgentAsker :execrows
INSERT INTO agent_askers (agent_id, principal_type, principal_id, granted_by) VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: RemoveAgentAsker :execrows
DELETE FROM agent_askers WHERE agent_id = $1 AND principal_type = $2 AND principal_id = $3;

-- Whether someone, with their groups, may ask an agent.
-- name: MayAskAgent :one
SELECT EXISTS (
    SELECT 1 FROM agent_askers
    WHERE agent_id = sqlc.arg(agent_id)
      AND ((principal_type = 'user' AND principal_id = sqlc.arg(person_id))
        OR (principal_type = 'group' AND principal_id = ANY(sqlc.arg(group_ids)::uuid[])))
);

-- The agents someone may ask that can be run: active, with instructions
-- and a model.
-- name: AgentsAskableBy :many
SELECT a.user_id, a.slug, u.name, s.instructions_id, s.model
FROM agents a
JOIN users u ON u.id = a.user_id AND u.is_active
JOIN agent_asking s ON s.agent_id = a.user_id
WHERE a.deleted_at IS NULL AND s.instructions_id IS NOT NULL AND s.model IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM agent_askers k
    WHERE k.agent_id = a.user_id
      AND ((k.principal_type = 'user' AND k.principal_id = sqlc.arg(person_id))
        OR (k.principal_type = 'group' AND k.principal_id = ANY(sqlc.arg(group_ids)::uuid[])))
  )
ORDER BY u.name, a.slug;

-- How many active people may ask an agent, Everyone counted as every person.
-- name: CountAgentAskers :one
SELECT count(*)::int FROM users u
WHERE u.kind = 'person' AND u.is_active
  AND EXISTS (
    SELECT 1 FROM agent_askers k
    WHERE k.agent_id = $1
      AND ((k.principal_type = 'user' AND k.principal_id = u.id)
        OR (k.principal_type = 'group' AND (
              k.principal_id IN (SELECT id FROM groups WHERE kind = 'everyone')
           OR k.principal_id IN (SELECT group_id FROM group_members WHERE user_id = u.id))))
  );

-- name: CreateAgentExchange :one
INSERT INTO agent_exchanges (id, agent_id, asker_id, scope) VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetAgentExchange :one
SELECT * FROM agent_exchanges WHERE id = $1;

-- name: SetAgentExchangeMessages :exec
UPDATE agent_exchanges SET messages = $2, updated_at = now() WHERE id = $1;

-- name: AddAgentAsk :exec
INSERT INTO agent_asks (id, agent_id, exchange_id, use_id, question, answer) VALUES ($1, $2, $3, $4, $5, $6);

-- Each question an agent was asked in the last 90 days and its answer,
-- without who asked.
-- name: AgentQuestions :many
SELECT id, question, answer, created_at FROM agent_asks
WHERE agent_id = $1 AND created_at >= sqlc.arg(since)
ORDER BY created_at DESC
LIMIT 200;

-- An agent's month: asks, how many people asked, and what it cost.
-- name: AgentAskStats :one
SELECT count(*)::int AS asks, count(DISTINCT person_id)::int AS askers, coalesce(sum(cost_micros), 0)::bigint AS cost_micros
FROM chat_uses WHERE agent_id = sqlc.arg(agent_id) AND created_at >= sqlc.arg(since);

-- name: CreateAgentChatUse :one
INSERT INTO chat_uses (id, person_id, model, agent_id) VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: DeleteAgentAsksBefore :execrows
DELETE FROM agent_asks WHERE created_at < $1;

-- name: DeleteAgentExchangesBefore :execrows
DELETE FROM agent_exchanges WHERE updated_at < $1;
