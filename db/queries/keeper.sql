-- The keeper (docs/adr/0063): each night it proposes wiki changes from a
-- person's new raw pages, and the person sees each proposal first. See
-- internal/chat/keeper.go.

-- name: GetKeeper :one
SELECT * FROM keepers WHERE person_id = $1;

-- SetKeeperOn switches a person's keeper. Switched on for the first time, it
-- starts from since, so the first night has the last days' pages to read and
-- not everything the person ever brought in.
-- name: SetKeeperOn :one
INSERT INTO keepers (person_id, is_on, kept_until) VALUES (sqlc.arg(person_id), sqlc.arg(is_on), sqlc.arg(since))
ON CONFLICT (person_id) DO UPDATE SET is_on = EXCLUDED.is_on, updated_at = now(),
    kept_until = COALESCE(keepers.kept_until, EXCLUDED.kept_until)
RETURNING *;

-- The people a night's keeper is due for: switched on, active, and with a raw
-- page of their own that changed since their last night and before this one.
-- name: DueKeepers :many
SELECT k.person_id FROM keepers k
JOIN users u ON u.id = k.person_id AND u.is_active AND u.kind = 'person'
WHERE k.is_on
  AND (k.kept_until IS NULL OR k.kept_until < sqlc.arg(night))
  AND EXISTS (
    SELECT 1 FROM documents d
    WHERE d.created_by = k.person_id AND d.space = 'raw' AND d.deleted_at IS NULL AND d.status = 'active'
      AND d.updated_at > coalesce(k.kept_until, '-infinity') AND d.updated_at <= sqlc.arg(night)
  )
ORDER BY k.person_id;

-- Claims a person's night: moves how far the keeper has read to the night,
-- and answers how far it had read before, or no row when another run has it.
-- name: ClaimKeeperNight :one
WITH before AS (
    SELECT kk.person_id, kk.kept_until FROM keepers kk WHERE kk.person_id = sqlc.arg(who) AND kk.is_on FOR UPDATE
)
UPDATE keepers k SET kept_until = sqlc.arg(night), updated_at = now()
FROM before
WHERE k.person_id = before.person_id AND (before.kept_until IS NULL OR before.kept_until < sqlc.arg(night))
RETURNING k.person_id, before.kept_until AS since;

-- SetKeeperUntil moves how far a keeper has read: back, when a night had more
-- pages than it reads at once, so the next one goes on from there.
-- name: SetKeeperUntil :exec
UPDATE keepers SET kept_until = $2, updated_at = now() WHERE person_id = $1;

-- name: SetKeeperNote :exec
UPDATE keepers SET note = $2, updated_at = now() WHERE person_id = $1;

-- A person's own raw pages that changed between two times, the oldest first.
-- name: KeeperRawPages :many
SELECT d.id, d.updated_at FROM documents d
WHERE d.created_by = sqlc.arg(person_id) AND d.space = 'raw' AND d.deleted_at IS NULL AND d.status = 'active'
  AND d.updated_at > sqlc.arg(since) AND d.updated_at <= sqlc.arg(until)
ORDER BY d.updated_at, d.id
LIMIT sqlc.arg(row_limit);

-- name: CreateKeeperProposal :one
INSERT INTO keeper_proposals (id, person_id, document_id, source_id, base_version, edits, edits_hash, reason, diff)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (person_id, document_id, edits_hash) DO NOTHING
RETURNING *;

-- name: CountKeeperProposalsHeld :one
SELECT count(*)::int FROM keeper_proposals WHERE person_id = $1 AND status = 'held';

-- A person's held proposals, newest first, each with its page and the raw
-- page it came from.
-- name: KeeperProposalsHeld :many
SELECT p.*,
       d.title AS document_title, d.space AS document_space, d.path AS document_path,
       d.slug AS document_slug, d.version AS document_version,
       COALESCE(r.title, '') AS source_title,
       COALESCE(r.path, '') AS source_path, COALESCE(r.slug, '') AS source_slug
FROM keeper_proposals p
JOIN documents d ON d.id = p.document_id AND d.deleted_at IS NULL
LEFT JOIN documents r ON r.id = p.source_id AND r.deleted_at IS NULL
WHERE p.person_id = sqlc.arg(person_id) AND p.status = 'held'
ORDER BY p.created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: GetKeeperProposal :one
SELECT * FROM keeper_proposals WHERE id = $1;

-- DecideKeeperProposal settles a held proposal, as its person. Only one
-- decision wins: a second finds it no longer held and changes nothing.
-- name: DecideKeeperProposal :one
UPDATE keeper_proposals SET status = sqlc.arg(status), suggestion_id = sqlc.narg(suggestion_id), decided_at = now()
WHERE id = sqlc.arg(id) AND person_id = sqlc.arg(person_id) AND status = 'held'
RETURNING *;

-- name: CreateKeeperChatUse :one
INSERT INTO chat_uses (id, person_id, model, purpose) VALUES ($1, $2, $3, 'keeper')
RETURNING *;
