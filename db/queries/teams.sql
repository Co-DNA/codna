-- Teams recordings fetched into raw (docs/adr/0041).

-- name: GetTeamsOrganiserByEmail :one
SELECT * FROM teams_organisers WHERE lower(email) = lower(sqlc.arg(email)::text);

-- name: UpsertTeamsOrganiser :one
-- One row per Microsoft user. Someone's email changing at Microsoft moves
-- the row to the new one; the delta link stays, since it is theirs.
INSERT INTO teams_organisers (ms_user_id, email, tenant_id)
VALUES (sqlc.arg(ms_user_id), lower(sqlc.arg(email)::text), sqlc.arg(tenant_id)::text)
ON CONFLICT (ms_user_id) DO UPDATE SET email = EXCLUDED.email, tenant_id = EXCLUDED.tenant_id, updated_at = now()
RETURNING *;

-- name: ClaimTeamsOrganisers :exec
-- Organisers found before there could be two tenants belong to the first.
UPDATE teams_organisers SET tenant_id = sqlc.arg(tenant_id)::text WHERE tenant_id IS NULL;

-- name: PeopleAtDomains :many
-- The people with an account at these email domains, for a domain listed in
-- CODNA_TEAMS_ORGANISERS: active people only, never agents or management.
SELECT lower(email)::text AS email FROM users
WHERE kind = 'person' AND is_active
  AND split_part(lower(email), '@', 2) = ANY(sqlc.arg(domains)::text[])
ORDER BY 1;

-- name: ListTeamsOrganisers :many
SELECT * FROM teams_organisers ORDER BY email;

-- name: SetTeamsDeltaLink :exec
UPDATE teams_organisers
SET delta_link = sqlc.narg(delta_link), last_polled_at = now(), last_error = NULL, updated_at = now()
WHERE ms_user_id = sqlc.arg(ms_user_id);

-- name: SetTeamsOrganiserError :exec
UPDATE teams_organisers
SET last_polled_at = now(), last_error = sqlc.arg(last_error), updated_at = now()
WHERE ms_user_id = sqlc.arg(ms_user_id);

-- name: AddTeamsRecording :execrows
-- Once per Graph ID, whatever Graph lists again.
INSERT INTO teams_recordings (graph_id, ms_user_id, meeting_id, content_url, recorded_at, ended_at)
VALUES (sqlc.arg(graph_id), sqlc.arg(ms_user_id), sqlc.arg(meeting_id), sqlc.arg(content_url),
        sqlc.narg(recorded_at), sqlc.narg(ended_at))
ON CONFLICT (graph_id) DO NOTHING;

-- name: DueTeamsRecordings :many
SELECT r.*, o.email AS organiser_email, coalesce(o.tenant_id, '')::text AS tenant_id
FROM teams_recordings r JOIN teams_organisers o USING (ms_user_id)
WHERE r.status IN ('waiting', 'unmatched') AND r.next_try_at <= now()
ORDER BY r.recorded_at NULLS LAST, r.created_at
LIMIT sqlc.arg(max_rows);

-- name: SetTeamsRecordingSubject :exec
UPDATE teams_recordings SET subject = sqlc.arg(subject), updated_at = now() WHERE graph_id = sqlc.arg(graph_id);

-- name: TeamsRecordingUnmatched :exec
UPDATE teams_recordings
SET status = 'unmatched', next_try_at = sqlc.arg(next_try_at), updated_at = now()
WHERE graph_id = sqlc.arg(graph_id) AND status IN ('waiting', 'unmatched');

-- name: TeamsRecordingFiled :exec
-- share asks for it to be shared with the people invited (docs/adr/0066).
UPDATE teams_recordings
SET status = 'filed', user_id = sqlc.arg(user_id), recording_id = sqlc.arg(recording_id),
    last_error = NULL, updated_at = now(),
    share_status = CASE WHEN sqlc.arg(share)::bool THEN 'due' ELSE share_status END,
    share_next_at = CASE WHEN sqlc.arg(share)::bool THEN now() ELSE share_next_at END
WHERE graph_id = sqlc.arg(graph_id);

-- name: TeamsRecordingTrouble :exec
-- A try that failed: again after next_try_at, or never (failed) once it has
-- been tried often enough.
UPDATE teams_recordings
SET attempts = attempts + 1, last_error = sqlc.arg(last_error), next_try_at = sqlc.arg(next_try_at),
    status = CASE WHEN attempts + 1 >= sqlc.arg(max_attempts)::int THEN 'failed' ELSE 'waiting' END,
    updated_at = now()
WHERE graph_id = sqlc.arg(graph_id);

-- name: ListTeamsRecordings :many
SELECT r.*, o.email AS organiser_email
FROM teams_recordings r JOIN teams_organisers o USING (ms_user_id)
WHERE (sqlc.arg(all_rows)::bool OR r.status <> 'filed' OR r.share_status IN ('due', 'failed'))
ORDER BY r.created_at DESC
LIMIT sqlc.arg(max_rows);

-- name: GetTeamsRecording :one
SELECT r.*, o.email AS organiser_email
FROM teams_recordings r JOIN teams_organisers o USING (ms_user_id)
WHERE r.graph_id = sqlc.arg(graph_id);

-- name: FindTeamsRecordings :many
-- By the ID a list shows (the first 10 hex characters of the Graph ID's
-- SHA-256, as teams.ShortID makes it), or by the start of the Graph ID.
SELECT graph_id FROM teams_recordings
WHERE graph_id LIKE sqlc.arg(prefix)::text || '%'
   OR left(encode(sha256(convert_to(graph_id, 'UTF8')), 'hex'), 10) = lower(sqlc.arg(prefix)::text)
LIMIT 2;

-- name: AssignTeamsRecording :exec
-- Management gives a recording to someone: it is filed for them at the next try.
UPDATE teams_recordings
SET status = 'waiting', user_id = sqlc.arg(user_id), attempts = 0, last_error = NULL,
    next_try_at = now(), updated_at = now()
WHERE graph_id = sqlc.arg(graph_id) AND status IN ('waiting', 'unmatched', 'failed');

-- name: RetryTeamsRecording :exec
UPDATE teams_recordings
SET status = 'waiting', attempts = 0, last_error = NULL, next_try_at = now(), updated_at = now()
WHERE graph_id = sqlc.arg(graph_id) AND status IN ('failed', 'unmatched');

-- name: DiscardTeamsRecording :exec
UPDATE teams_recordings
SET status = 'discarded', updated_at = now()
WHERE graph_id = sqlc.arg(graph_id) AND status IN ('waiting', 'unmatched', 'failed');

-- name: CountTeamsRecordings :many
SELECT ms_user_id, status, count(*)::int AS n FROM teams_recordings GROUP BY ms_user_id, status;

-- name: DueTeamsShares :many
-- Filed recordings waiting to be shared with the people invited to the
-- meeting (docs/adr/0066), with the page each became: none, if the recording
-- or its page has since gone.
SELECT r.*, o.email AS organiser_email, coalesce(o.tenant_id, '')::text AS tenant_id, rec.document_id
FROM teams_recordings r
JOIN teams_organisers o USING (ms_user_id)
LEFT JOIN recordings rec ON rec.id = r.recording_id
WHERE r.status = 'filed' AND r.share_status = 'due' AND r.share_next_at <= now()
ORDER BY r.share_next_at
LIMIT sqlc.arg(max_rows);

-- name: TeamsInvitedAccounts :many
-- The people invited to a meeting who have an account here: by Microsoft ID,
-- for anyone the importer has already found at Microsoft, then by the address
-- Microsoft names. Active people only, never agents or management.
SELECT u.id, u.email, u.name FROM users u
WHERE u.kind = 'person' AND u.is_active
  AND (lower(u.email) = ANY(sqlc.arg(addresses)::text[])
       OR lower(u.email) IN (SELECT lower(o.email) FROM teams_organisers o
                             WHERE o.ms_user_id = ANY(sqlc.arg(ms_user_ids)::text[])))
ORDER BY u.name, u.email;

-- name: TeamsRecordingShared :exec
UPDATE teams_recordings
SET share_status = 'shared', shared_at = now(), shared_with = sqlc.arg(shared_with),
    share_error = NULL, updated_at = now()
WHERE graph_id = sqlc.arg(graph_id);

-- name: TeamsShareTrouble :exec
-- A try at sharing that failed: again after share_next_at, or never (failed)
-- once it has been tried often enough.
UPDATE teams_recordings
SET share_attempts = share_attempts + 1, share_error = sqlc.arg(share_error),
    share_next_at = sqlc.arg(share_next_at),
    share_status = CASE WHEN share_attempts + 1 >= sqlc.arg(max_attempts)::int THEN 'failed' ELSE 'due' END,
    updated_at = now()
WHERE graph_id = sqlc.arg(graph_id);

-- name: TeamsShareDropped :exec
-- Nothing left to share: the recording or its page is gone.
UPDATE teams_recordings
SET share_status = 'none', share_error = NULL, updated_at = now()
WHERE graph_id = sqlc.arg(graph_id);

-- name: ShareTeamsRecording :execrows
-- Management asks for a filed recording to be shared with the people invited:
-- done at the next run.
UPDATE teams_recordings
SET share_status = 'due', share_attempts = 0, share_error = NULL, share_next_at = now(), updated_at = now()
WHERE graph_id = sqlc.arg(graph_id) AND status = 'filed';

-- name: CountTeamsShares :many
-- Filed recordings whose sharing is not done, by organiser.
SELECT ms_user_id, share_status, count(*)::int AS n FROM teams_recordings
WHERE status = 'filed' AND share_status IN ('due', 'failed')
GROUP BY ms_user_id, share_status;

-- name: TeamsRecordingsOnTheWay :many
-- A person's recent Teams recordings that are not filed yet: of meetings
-- they organised, or given to them by management. Home says they are on
-- their way (docs/adr/0041).
SELECT r.graph_id, r.subject, r.recorded_at, r.status, r.attempts, r.next_try_at
FROM teams_recordings r JOIN teams_organisers o USING (ms_user_id)
WHERE r.status IN ('waiting', 'failed')
  AND (r.user_id = sqlc.arg(user_id) OR (r.user_id IS NULL AND lower(o.email) = lower(sqlc.arg(email)::text)))
  AND coalesce(r.recorded_at, r.created_at) > now() - interval '7 days'
ORDER BY coalesce(r.recorded_at, r.created_at) DESC
LIMIT 10;
