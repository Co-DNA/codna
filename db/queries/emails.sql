-- Email automations send the instance's members (docs/adr/0023), one row per
-- recipient, sent by the outbox after the run commits.

-- name: CreateAutomationEmail :exec
INSERT INTO automation_emails (
    id, automation_id, run_id, action_index, recipient_id, address, subject, body
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: GetAutomationEmail :one
SELECT * FROM automation_emails WHERE id = $1;

-- name: FinishAutomationEmail :exec
UPDATE automation_emails SET
    status = sqlc.arg(status), attempts = sqlc.arg(attempts),
    last_error = sqlc.narg(last_error), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: AutomationEmailAttemptFailed :exec
UPDATE automation_emails SET attempts = sqlc.arg(attempts), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- How many emails an automation's runs wrote since a time: its daily limit.
-- name: AutomationEmailsSince :one
SELECT count(*)::int FROM automation_emails
WHERE automation_id = sqlc.arg(automation_id) AND created_at >= sqlc.arg(since);

-- How each email action of these runs went, recipient by recipient.
-- name: EmailsForRuns :many
SELECT run_id, action_index, status, attempts, last_error, finished_at
FROM automation_emails WHERE run_id = ANY(sqlc.arg(run_ids)::uuid[])
ORDER BY run_id, action_index, created_at;
