-- name: CreateAutomation :one
INSERT INTO automations (
    id, name, description, kind, enabled, trigger_events, scope,
    schedule, timezone, next_run_at, script, script_hash, owner_id, model, connection_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, sqlc.narg(connection_id))
RETURNING *;

-- name: GetAutomation :one
SELECT * FROM automations WHERE id = $1;

-- MatchingAutomations finds event-driven automations whose trigger list covers
-- this event. The scope JSONB is a second, cheaper filter applied here so the
-- sandbox is never started for an event the script would immediately ignore.
-- An automation acts as its owner, so a deactivated owner's automations do
-- not run: they are left out here rather than failing on every event, and come
-- back by themselves when the owner is reactivated. The same filter is on the
-- schedule queries below.
-- name: MatchingAutomations :many
SELECT * FROM automations
WHERE enabled
  AND kind = 'event'
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = automations.owner_id AND u.is_active)
  AND trigger_events @> ARRAY[sqlc.arg(event_type)::text]
  AND (scope->>'space'      IS NULL OR scope->>'space'      = sqlc.narg(space)::text)
  -- A folder and what is beneath it, as everywhere else: "se" is not a
  -- prefix of "se-old". Trimmed, because scopes stored before this was a
  -- folder may say "se/".
  AND (coalesce(trim(both '/' from scope->>'pathPrefix'), '') = ''
       OR sqlc.narg(doc_path)::text = trim(both '/' from scope->>'pathPrefix')
       OR sqlc.narg(doc_path)::text LIKE trim(both '/' from scope->>'pathPrefix') || '/%')
  -- Every tag the scope names must be on the document. Expressed as
  -- containment over a jsonb array built from the document's tags, because the
  -- scope is jsonb and the tags are text[].
  AND (scope->'tags' IS NULL
       OR jsonb_typeof(scope->'tags') <> 'array'
       OR to_jsonb(sqlc.arg(doc_tags)::text[]) @> (scope->'tags'))
  -- One page (docs/adr/0055), by its id.
  AND (coalesce(scope->>'document', '') = ''
       OR scope->>'document' = sqlc.narg(doc_id)::text)
ORDER BY created_at;

-- ListeningAutomations finds the incoming automations listening to a
-- connection (docs/adr/0027), whose owners are still here.
-- name: ListeningAutomations :many
SELECT * FROM automations
WHERE enabled
  AND kind = 'incoming'
  AND connection_id = $1
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = automations.owner_id AND u.is_active)
ORDER BY created_at;

-- LockDueAutomation takes the row lock on one due automation and holds it for
-- the caller's transaction.
--
-- The schedule lives in Postgres rather than an in-process scheduler precisely
-- so this works: SKIP LOCKED means several replicas neither double-fire a tick
-- nor drop one.
--
-- Selecting rather than updating, because the next run time cannot be computed
-- in SQL -- it needs the cron expression and the timezone. An UPDATE that set
-- next_run_at to now() and left the real value to a second statement would
-- leave the row *still due* in between, and another replica claims it in that
-- window. The lock must therefore be held across the computation, which means
-- the caller owns the transaction.
-- name: LockDueAutomation :one
SELECT * FROM automations
WHERE enabled AND kind = 'schedule' AND next_run_at IS NOT NULL AND next_run_at <= now()
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = automations.owner_id AND u.is_active)
ORDER BY next_run_at
FOR UPDATE SKIP LOCKED
LIMIT 1;

-- name: AdvanceSchedule :exec
UPDATE automations SET last_run_at = now(), next_run_at = $2, updated_at = now()
WHERE id = $1;

-- name: DueAutomationCount :one
SELECT count(*) FROM automations
WHERE enabled AND kind = 'schedule' AND next_run_at IS NOT NULL AND next_run_at <= now()
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = automations.owner_id AND u.is_active);

-- Switching an automation on clears why it was last switched off: that
-- reason was about runs before it was mended.
-- name: SetAutomationEnabled :exec
UPDATE automations SET
    enabled         = sqlc.arg(enabled),
    disabled_reason = CASE WHEN sqlc.arg(enabled) THEN NULL ELSE disabled_reason END,
    disabled_at     = CASE WHEN sqlc.arg(enabled) THEN NULL ELSE disabled_at END,
    updated_at      = now()
WHERE id = sqlc.arg(id);

-- SwitchOffFailingAutomation is CoDNA turning an automation off, and keeping
-- why, so the owner sees the reason where they see that it is off.
-- name: SwitchOffFailingAutomation :exec
UPDATE automations SET
    enabled = false, disabled_reason = sqlc.arg(reason), disabled_at = now(), updated_at = now()
WHERE id = sqlc.arg(id);

-- Every run is recorded with the actions it proposed and whether each was
-- applied, so a script failing against its owner's permissions is discoverable
-- rather than merely ineffective.
-- name: RecordAutomationRun :one
INSERT INTO automation_runs (
    id, automation_id, event_id, status, duration_ms, memory_peak,
    limit_hit, actions, reads, logs, error, inputs, state
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, sqlc.narg(state))
RETURNING *;

-- What a run's reads answered is kept 30 days (docs/adr/0025).
-- name: ClearRunInputsBefore :execrows
UPDATE automation_runs SET inputs = NULL, state = NULL
WHERE (inputs IS NOT NULL OR state IS NOT NULL) AND created_at < sqlc.arg(before);

-- An automation's state (docs/adr/0029), one key at a time: a value set, or
-- taken out when it is null.
-- name: RememberState :exec
UPDATE automations SET state = CASE
    WHEN sqlc.arg(value)::jsonb = 'null'::jsonb THEN state - sqlc.arg(key)::text
    ELSE jsonb_set(state, ARRAY[sqlc.arg(key)::text], sqlc.arg(value)::jsonb, true)
END
WHERE id = sqlc.arg(id);

-- A number added to a key, by the database, so runs at once both count. A
-- key that holds no number counts from 0.
-- name: AddState :exec
UPDATE automations SET state = jsonb_set(state, ARRAY[sqlc.arg(key)::text], to_jsonb(
    CASE WHEN jsonb_typeof(state -> sqlc.arg(key)::text) = 'number'
         THEN (state ->> sqlc.arg(key)::text)::numeric ELSE 0 END + CAST(sqlc.arg(by)::float8 AS numeric)), true)
WHERE id = sqlc.arg(id);

-- Its owner clears it, all of it or one key.
-- name: ClearState :exec
UPDATE automations SET state = CASE
    WHEN sqlc.narg(key)::text IS NULL THEN '{}'::jsonb ELSE state - sqlc.narg(key)::text END
WHERE id = sqlc.arg(id);

-- name: RecentAutomationRuns :many
SELECT * FROM automation_runs
WHERE automation_id = $1
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: ListAutomations :many
SELECT * FROM automations
WHERE (sqlc.narg(owner_id)::uuid IS NULL OR owner_id = sqlc.narg(owner_id)::uuid)
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: UpdateAutomation :one
UPDATE automations SET
    kind            = sqlc.arg(kind),
    name            = $2,
    description     = $3,
    enabled         = $4,
    trigger_events  = $5,
    scope           = $6,
    schedule        = $7,
    timezone        = $8,
    next_run_at     = $9,
    script          = $10,
    script_hash     = $11,
    model           = sqlc.narg(model),
    connection_id   = sqlc.narg(connection_id),
    disabled_reason = CASE WHEN $4 THEN NULL ELSE disabled_reason END,
    disabled_at     = CASE WHEN $4 THEN NULL ELSE disabled_at END,
    updated_at      = now()
WHERE id = $1
RETURNING *;

-- name: DeleteAutomation :exec
DELETE FROM automations WHERE id = $1;

-- name: GetAutomationRun :one
SELECT * FROM automation_runs WHERE id = $1;

-- name: SetAutomationNextRun :exec
UPDATE automations SET next_run_at = $2, updated_at = now() WHERE id = $1;

/* ---------------------------------------- steps that run later (adr/0031) -- */

-- A key replaces the step waiting under it.
-- name: ReplaceLater :exec
UPDATE automation_laters SET status = 'replaced', finished_at = now()
WHERE automation_id = sqlc.arg(automation_id) AND key = sqlc.arg(key) AND status = 'waiting';

-- name: CreateLater :exec
INSERT INTO automation_laters (id, automation_id, due_at, key, then_value, step, asked_by_run)
VALUES ($1, $2, $3, sqlc.narg(key), $4, $5, $6);

-- name: WaitingCount :one
SELECT count(*)::int FROM automation_laters WHERE automation_id = $1 AND status = 'waiting';

-- The next step due, claimed so no other process runs it. Its automation is
-- read too, with whether its owner is still here.
-- name: ClaimDueLater :one
UPDATE automation_laters SET status = 'claimed'
WHERE id = (
    SELECT l.id FROM automation_laters l
    WHERE l.status = 'waiting' AND l.due_at <= now()
    ORDER BY l.due_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING *;

-- name: FinishLater :exec
UPDATE automation_laters SET status = sqlc.arg(status), run_id = sqlc.narg(run_id), note = sqlc.narg(note),
    finished_at = now()
WHERE id = sqlc.arg(id);

-- What waits, and what ran or was dropped in the last 30 days, soonest first.
-- name: LatersFor :many
SELECT * FROM automation_laters
WHERE automation_id = $1 AND (status = 'waiting' OR finished_at > now() - interval '30 days')
ORDER BY status <> 'waiting', CASE WHEN status = 'waiting' THEN due_at END, finished_at DESC
LIMIT $2;

-- Its owner cancels one waiting step, or all of them.
-- name: CancelLaters :execrows
UPDATE automation_laters SET status = 'cancelled', finished_at = now()
WHERE automation_id = sqlc.arg(automation_id) AND status = 'waiting'
  AND (sqlc.narg(id)::uuid IS NULL OR id = sqlc.narg(id)::uuid);

-- name: PruneLaters :execrows
DELETE FROM automation_laters WHERE status <> 'waiting' AND status <> 'claimed' AND finished_at < $1;
