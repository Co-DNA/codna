-- Moving what a departed person owned to someone who stays. See migration
-- 00003 and people.Transfer.

-- What a person owns, for the transfer dialog: live and trashed documents
-- (the new owner can restore the trashed ones), and automations by state.
-- name: OwnedCounts :one
SELECT
    (SELECT count(*) FROM documents d WHERE d.created_by = $1 AND d.deleted_at IS NULL)::bigint     AS documents_live,
    (SELECT count(*) FROM documents d WHERE d.created_by = $1 AND d.deleted_at IS NOT NULL)::bigint AS documents_deleted,
    (SELECT count(*) FROM automations a WHERE a.owner_id = $1 AND a.enabled)::bigint               AS automations_enabled,
    (SELECT count(*) FROM automations a WHERE a.owner_id = $1 AND NOT a.enabled)::bigint           AS automations_disabled;

-- The owner changes and nothing else does: not the version an editor is
-- holding, not updated_at, which would reshuffle everyone's "recently
-- updated".
-- name: TransferDocuments :many
UPDATE documents SET created_by = sqlc.arg(to_user)
WHERE created_by = sqlc.arg(from_user)
RETURNING id;

-- Automations arrive switched off: a script acts as its owner, and the new
-- owner should read it before it acts as them. Without why they were last
-- switched off, which was about runs that do not come with them, and without
-- what they remembered from one run to the next, which they read as the
-- person who left.
-- name: TransferAutomations :many
UPDATE automations SET owner_id = sqlc.arg(to_user), enabled = false,
    disabled_reason = NULL, disabled_at = NULL, state = '{}'::jsonb, updated_at = now()
WHERE owner_id = sqlc.arg(from_user)
RETURNING id;

-- name: RecordOwnerChange :exec
INSERT INTO document_owner_changes (id, document_id, from_user, to_user, transfer_id)
VALUES ($1, $2, $3, $4, $5);

-- name: OwnerChangesForDocument :many
SELECT * FROM document_owner_changes
WHERE document_id = $1
ORDER BY created_at DESC;

-- A transferred automation starts afresh. Everything it kept was written
-- while it acted as the person who left, and can name or quote documents only
-- that person could read, which are not transferred: its runs with their logs
-- and actions, the steps it left waiting with what they were to be given, what
-- it sent or was about to send, the connections its state carried data from,
-- and what was tried on it. What its asks sent a model goes too (the record
-- of what they cost stays). A question it still waits on is taken back: its
-- answer would run the script as its new owner, with what the old run wrote.
-- name: ForgetAutomationsPast :execrows
WITH gone AS (SELECT unnest(sqlc.arg(ids)::uuid[]) AS id),
laters AS (DELETE FROM automation_laters WHERE automation_id IN (SELECT id FROM gone)),
deliveries AS (DELETE FROM automation_deliveries WHERE automation_id IN (SELECT id FROM gone)),
emails AS (DELETE FROM automation_emails WHERE automation_id IN (SELECT id FROM gone)),
sources AS (DELETE FROM automation_sources WHERE automation_id IN (SELECT id FROM gone)),
tries AS (DELETE FROM improvements WHERE automation_id IN (SELECT id FROM gone)),
asks AS (UPDATE model_asks SET prompt = '', documents = '{}'
         WHERE automation_id IN (SELECT id FROM gone) AND status <> 'queued'),
asked AS (UPDATE questions SET status = 'withdrawn', ended_at = now()
          WHERE automation_id IN (SELECT id FROM gone) AND status = 'waiting')
DELETE FROM automation_runs WHERE automation_id IN (SELECT id FROM gone);
