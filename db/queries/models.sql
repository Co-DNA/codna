-- A model a script asks (docs/adr/0026): provider keys, and every ask.

-- name: SetModelKey :exec
INSERT INTO model_keys (provider, key_sealed) VALUES ($1, $2)
ON CONFLICT (provider) DO UPDATE SET key_sealed = EXCLUDED.key_sealed, updated_at = now();

-- name: DeleteModelKey :execrows
DELETE FROM model_keys WHERE provider = $1;

-- name: GetModelKey :one
SELECT * FROM model_keys WHERE provider = $1;

-- name: ModelKeyProviders :many
SELECT provider, updated_at FROM model_keys ORDER BY provider;

-- name: CreateModelAsk :one
INSERT INTO model_asks (
    id, automation_id, automation_name, run_id, action_index, owner_id, model, prompt, documents,
    into_address, title, preview, sources, source_pages
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
        coalesce(sqlc.arg(sources)::uuid[], '{}'), coalesce(sqlc.arg(source_pages)::uuid[], '{}'))
RETURNING *;

-- name: GetModelAsk :one
SELECT * FROM model_asks WHERE id = $1;

-- name: FinishModelAsk :exec
UPDATE model_asks SET
    status = sqlc.arg(status), attempts = sqlc.arg(attempts),
    tokens_in = sqlc.arg(tokens_in), tokens_out = sqlc.arg(tokens_out), cost_micros = sqlc.arg(cost_micros),
    error = sqlc.narg(error), document_id = sqlc.narg(document_id), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: ModelAskAttemptFailed :exec
UPDATE model_asks SET attempts = sqlc.arg(attempts), error = sqlc.arg(error)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: ModelAsksForRuns :many
SELECT * FROM model_asks WHERE run_id = ANY(sqlc.arg(run_ids)::uuid[]);

-- What the instance spent since a time, at list price: every ask that
-- finished, every message in a person's chat (docs/adr/0050) but those on
-- the person's own key (docs/adr/0071), and what
-- embedding pages and queries cost (docs/adr/0064), which the instance's
-- budget covers too.
-- name: ModelSpentSince :one
SELECT (coalesce((SELECT sum(a.cost_micros) FROM model_asks a WHERE a.created_at >= sqlc.arg(since)), 0)
      + coalesce((SELECT sum(c.cost_micros) FROM chat_uses c WHERE c.created_at >= sqlc.arg(since) AND NOT c.own_key), 0)
      + coalesce((SELECT sum(e.cost_micros) FROM embedding_uses e WHERE e.day >= (sqlc.arg(since)::timestamptz)::date), 0))::bigint;

-- Use since a time, by person, automation and model, for management.
-- name: ModelUsageSince :many
SELECT m.owner_id, u.email AS owner_email, u.name AS owner_name, m.automation_id, m.automation_name, m.model,
       count(*)::int AS asks,
       count(*) FILTER (WHERE m.status = 'failed')::int AS failed,
       sum(m.tokens_in)::bigint AS tokens_in, sum(m.tokens_out)::bigint AS tokens_out,
       sum(m.cost_micros)::bigint AS cost_micros
FROM model_asks m
JOIN users u ON u.id = m.owner_id
WHERE m.created_at >= sqlc.arg(since)
GROUP BY m.owner_id, u.email, u.name, m.automation_id, m.automation_name, m.model
ORDER BY cost_micros DESC;

-- A person's own use since a time, by automation and model: what they see
-- of their agents in their settings and on each one's page.
-- name: ModelUsageForOwnerSince :many
SELECT m.automation_id, m.automation_name, m.model,
       count(*)::int AS asks,
       count(*) FILTER (WHERE m.status = 'failed')::int AS failed,
       sum(m.tokens_in)::bigint AS tokens_in, sum(m.tokens_out)::bigint AS tokens_out,
       sum(m.cost_micros)::bigint AS cost_micros
FROM model_asks m
WHERE m.owner_id = sqlc.arg(owner_id) AND m.created_at >= sqlc.arg(since)
GROUP BY m.automation_id, m.automation_name, m.model
ORDER BY cost_micros DESC;

-- The last page each automation's model wrote, where it is now, for the
-- Agents page. A page since deleted is no report, and nor is one written for
-- an owner the automation has since been transferred from.
-- name: LatestModelReports :many
SELECT DISTINCT ON (m.automation_id) m.automation_id, m.finished_at,
       d.id AS document_id, d.space, d.path, d.slug, d.title
FROM model_asks m
JOIN automations a ON a.id = m.automation_id AND a.owner_id = m.owner_id
JOIN documents d ON d.id = m.document_id AND d.deleted_at IS NULL
WHERE m.automation_id = ANY(sqlc.arg(automation_ids)::uuid[]) AND m.status = 'done' AND NOT m.preview
ORDER BY m.automation_id, m.finished_at DESC;

-- What an ask was sent is kept 30 days, as a run's reads are: it holds what
-- the script read (docs/adr/0026). Its record of use stays.
-- name: ClearModelAskPromptsBefore :execrows
UPDATE model_asks SET prompt = ''
WHERE prompt <> '' AND status <> 'queued' AND created_at < sqlc.arg(before);

-- A person's own keys (docs/adr/0071): sealed, with the models each lists.

-- name: SetPersonModelKey :exec
INSERT INTO person_model_keys (person_id, provider, key_sealed, models)
VALUES (sqlc.arg(person_id), sqlc.arg(provider), sqlc.arg(key_sealed), sqlc.arg(models)::text[])
ON CONFLICT (person_id, provider) DO UPDATE SET
    key_sealed = EXCLUDED.key_sealed, models = EXCLUDED.models, checked_at = now(), updated_at = now();

-- name: SetPersonModelKeyModels :exec
UPDATE person_model_keys SET models = sqlc.arg(models)::text[], checked_at = now()
WHERE person_id = sqlc.arg(person_id) AND provider = sqlc.arg(provider);

-- name: DeletePersonModelKey :execrows
DELETE FROM person_model_keys WHERE person_id = $1 AND provider = $2;

-- name: GetPersonModelKey :one
SELECT * FROM person_model_keys WHERE person_id = $1 AND provider = $2;

-- Never the key.
-- name: PersonModelKeys :many
SELECT provider, models, checked_at, updated_at FROM person_model_keys
WHERE person_id = $1 ORDER BY provider;

-- name: PersonModelChoice :one
SELECT model FROM person_model_choice WHERE person_id = $1;

-- name: SetPersonModelChoice :exec
INSERT INTO person_model_choice (person_id, model) VALUES ($1, $2)
ON CONFLICT (person_id) DO UPDATE SET model = EXCLUDED.model, updated_at = now();

-- name: DeletePersonModelChoice :exec
DELETE FROM person_model_choice WHERE person_id = $1;
