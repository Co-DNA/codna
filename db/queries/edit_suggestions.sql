-- Suggested changes to a page (docs/adr/0024): anyone who can read a page
-- suggests, anyone who can edit it decides, and accepting is an ordinary
-- edit. See internal/suggest/edits.go.

-- name: CreateEditSuggestion :one
INSERT INTO edit_suggestions (
    id, document_id, base_version, edits, title, tags, reason, diff, edits_hash, suggested_by, via
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, sqlc.narg(via))
ON CONFLICT (document_id, edits_hash) DO NOTHING
RETURNING *;

-- name: GetEditSuggestion :one
SELECT * FROM edit_suggestions WHERE id = $1;

-- name: EditSuggestionForChange :one
SELECT * FROM edit_suggestions WHERE document_id = $1 AND edits_hash = $2;

-- ReviveEditSuggestion makes a withdrawn suggestion wait again, as whoever
-- suggests the same change next: withdrawing is not a rejection.
-- name: ReviveEditSuggestion :one
UPDATE edit_suggestions SET
    status = 'pending', base_version = sqlc.arg(base_version), reason = sqlc.arg(reason),
    diff = sqlc.arg(diff), suggested_by = sqlc.arg(suggested_by), created_at = now(),
    decided_by = NULL, decided_at = NULL, decision_reason = NULL, accepted_version = NULL
WHERE id = sqlc.arg(id) AND status = 'withdrawn'
RETURNING *;

-- PendingEditSuggestionCounts is how many of one suggester's suggestions wait:
-- on one page, and in all. Both are capped.
-- name: PendingEditSuggestionCounts :one
SELECT count(*) FILTER (WHERE document_id = sqlc.arg(document_id))::int AS on_page,
       count(*)::int AS in_all
FROM edit_suggestions
WHERE suggested_by = sqlc.arg(suggested_by) AND status = 'pending';

-- DecideEditSuggestion settles a waiting suggestion. Only one decision wins:
-- a second finds it no longer pending and changes nothing.
-- name: DecideEditSuggestion :one
UPDATE edit_suggestions SET
    status = sqlc.arg(status), decided_by = sqlc.narg(decided_by), decided_at = now(),
    decision_reason = sqlc.narg(decision_reason)
WHERE id = sqlc.arg(id) AND status = 'pending'
RETURNING *;

-- ReopenEditSuggestion undoes an accept whose edit could not be saved, so the
-- suggestion waits again rather than say it was taken.
-- name: ReopenEditSuggestion :exec
UPDATE edit_suggestions SET status = 'pending', decided_by = NULL, decided_at = NULL
WHERE id = $1 AND status = 'accepted' AND accepted_version IS NULL;

-- name: SetEditSuggestionAccepted :one
UPDATE edit_suggestions SET accepted_version = sqlc.arg(version)
WHERE id = sqlc.arg(id)
RETURNING *;

-- EditSuggestionsAwaitingDecision is the inbox view: suggestions waiting on
-- pages this person can edit, which is who decides. Never on raw, which is
-- never edited.
-- name: EditSuggestionsAwaitingDecision :many
SELECT s.*,
       d.title AS document_title, d.space AS document_space, d.path AS document_path,
       d.slug AS document_slug, d.version AS document_version,
       COALESCE(u.name, '') AS suggester_name, COALESCE(u.email, '') AS suggester_email,
       COALESCE(u.kind, '') AS suggester_kind, COALESCE(ag.slug, '') AS suggester_agent
FROM edit_suggestions s
JOIN documents d ON d.id = s.document_id AND d.deleted_at IS NULL
LEFT JOIN users u ON u.id = s.suggested_by
LEFT JOIN agents ag ON ag.user_id = s.suggested_by
WHERE s.status = 'pending'
  AND d.space <> 'raw'
  AND (
      d.created_by = sqlc.arg(actor_id)
      OR EXISTS (
          SELECT 1 FROM document_access a
          WHERE a.document_id = d.id AND a.permission = 'write'
            AND (
                (a.principal_type = 'user'  AND a.principal_id = sqlc.arg(actor_id))
             OR (a.principal_type = 'group' AND a.principal_id = ANY(sqlc.arg(group_ids)::uuid[]))
            )
      )
  )
  AND d.id NOT IN (SELECT codna_hidden_documents(sqlc.arg(actor_id), sqlc.arg(group_ids)::uuid[]))
ORDER BY s.created_at DESC
LIMIT sqlc.arg(row_limit);

-- EditSuggestionsForDocument lists one page's suggestions, waiting ones
-- first. Who may see which is decided by the service: an editor all of
-- them, anyone else their own.
-- name: EditSuggestionsForDocument :many
SELECT s.*,
       d.title AS document_title, d.space AS document_space, d.path AS document_path,
       d.slug AS document_slug, d.version AS document_version,
       COALESCE(u.name, '') AS suggester_name, COALESCE(u.email, '') AS suggester_email,
       COALESCE(u.kind, '') AS suggester_kind, COALESCE(ag.slug, '') AS suggester_agent
FROM edit_suggestions s
JOIN documents d ON d.id = s.document_id
LEFT JOIN users u ON u.id = s.suggested_by
LEFT JOIN agents ag ON ag.user_id = s.suggested_by
WHERE s.document_id = sqlc.arg(document_id)
  AND (sqlc.narg(suggested_by)::uuid IS NULL OR s.suggested_by = sqlc.narg(suggested_by))
ORDER BY (s.status = 'pending') DESC, s.created_at DESC
LIMIT sqlc.arg(row_limit);

-- EditSuggestionsBySuggester is what one suggester suggested, newest first,
-- with how each went.
-- name: EditSuggestionsBySuggester :many
SELECT s.*,
       d.title AS document_title, d.space AS document_space, d.path AS document_path,
       d.slug AS document_slug, d.version AS document_version,
       COALESCE(u.name, '') AS suggester_name, COALESCE(u.email, '') AS suggester_email,
       COALESCE(u.kind, '') AS suggester_kind, COALESCE(ag.slug, '') AS suggester_agent
FROM edit_suggestions s
JOIN documents d ON d.id = s.document_id AND d.deleted_at IS NULL
LEFT JOIN users u ON u.id = s.suggested_by
LEFT JOIN agents ag ON ag.user_id = s.suggested_by
WHERE s.suggested_by = sqlc.arg(suggested_by)
ORDER BY s.created_at DESC
LIMIT sqlc.arg(row_limit);

-- EditSuggestionDetail is one suggestion with its page and its suggester.
-- name: EditSuggestionDetail :one
SELECT s.*,
       d.title AS document_title, d.space AS document_space, d.path AS document_path,
       d.slug AS document_slug, d.version AS document_version,
       COALESCE(u.name, '') AS suggester_name, COALESCE(u.email, '') AS suggester_email,
       COALESCE(u.kind, '') AS suggester_kind, COALESCE(ag.slug, '') AS suggester_agent
FROM edit_suggestions s
JOIN documents d ON d.id = s.document_id
LEFT JOIN users u ON u.id = s.suggested_by
LEFT JOIN agents ag ON ag.user_id = s.suggested_by
WHERE s.id = $1;
