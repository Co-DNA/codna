-- Meetings held through a meetings service and recorded into raw. See
-- docs/meetings.md.

-- CreateMeetingRecording records a meeting that has started: its page is filed
-- already, its original arrives once the call is over, and until then the worker
-- follows it at the service.
-- name: CreateMeetingRecording :one
INSERT INTO recordings (id, user_id, title, filename, source, status, ingestion_id, document_id,
                        attempt, check_at)
VALUES ($1, $2, $3, $4, 'meeting', 'meeting', $5, $6, $7, sqlc.arg(check_at))
RETURNING *;

-- name: CreateMeeting :one
INSERT INTO meetings (recording_id, service_id, guest_url, status, starts_at, opens_at)
VALUES ($1, $2, $3, $4, sqlc.narg(starts_at), sqlc.narg(opens_at))
RETURNING *;

-- name: GetMeeting :one
SELECT * FROM meetings WHERE recording_id = $1;

-- SeeMeeting records how the service last described a meeting.
-- name: SeeMeeting :exec
UPDATE meetings SET
    status = sqlc.arg(status), started_at = sqlc.narg(started_at), ended_at = sqlc.narg(ended_at),
    participants = sqlc.arg(participants), seen_at = now(), updated_at = now()
WHERE recording_id = sqlc.arg(recording_id);

-- name: ReleaseMeeting :exec
UPDATE meetings SET released_at = now(), updated_at = now()
WHERE recording_id = $1 AND released_at IS NULL;

-- WakeMeeting has the worker look at a meeting now rather than at its next
-- turn: someone ended it, and the recording is on its way.
-- name: WakeMeeting :exec
UPDATE recordings SET check_at = now(), updated_at = now()
WHERE id = $1 AND status = 'meeting';

-- SetRecordingMedia records what a meeting's mix turned out to be, once kept.
-- name: SetRecordingMedia :exec
UPDATE recordings SET
    filename = sqlc.arg(filename), mime_type = sqlc.arg(mime_type), byte_size = sqlc.arg(byte_size),
    received_at = NULL, updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id);

-- SetIngestionOriginal keeps an original that arrived after its page was
-- filed: a meeting's recording. One kept already is left as it is.
-- name: SetIngestionOriginal :execrows
UPDATE ingestions SET
    storage_key = sqlc.arg(storage_key), filename = sqlc.arg(filename), mime_type = sqlc.arg(mime_type),
    byte_size = sqlc.arg(byte_size), updated_at = now()
WHERE id = sqlc.arg(id) AND storage_key IS NULL;

-- name: InsertRecordingTrack :exec
INSERT INTO recording_tracks (recording_id, n, speaker, offset_seconds, filename, mime_type, byte_size, storage_key)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: RecordingTracks :many
SELECT * FROM recording_tracks WHERE recording_id = $1 ORDER BY n;

-- name: DeleteRecordingTracks :exec
DELETE FROM recording_tracks WHERE recording_id = $1;

-- name: SetRecordingTitle :exec
UPDATE recordings SET title = sqlc.arg(title), updated_at = now() WHERE id = sqlc.arg(id);

-- MeetingInvites are the invitations to meetings still on that this person
-- has not answered: what a banner in any page they have open offers to join.
-- name: MeetingInvites :many
SELECT n.id, n.payload, n.created_at, r.document_id
FROM notifications n
JOIN recordings r ON r.document_id = n.subject_id AND r.source = 'meeting'
JOIN meetings m ON m.recording_id = r.id
WHERE n.recipient_id = $1 AND n.type = 'meeting.invite' AND n.subject_type = 'document'
  AND n.status = 'unread'
  AND r.status = 'meeting' AND m.status IN ('waiting','live')
ORDER BY n.created_at DESC
LIMIT 20;

-- SignalMeetingInvites tells everyone with an unanswered invitation to a meeting
-- that it has opened, in every tab they have open: the banner with Join is theirs
-- from now on (MeetingInvites leaves a planned meeting out until then).
-- name: SignalMeetingInvites :exec
SELECT pg_notify('codna_live', 'inbox user:' || n.recipient_id::text)
FROM notifications n
WHERE n.type = 'meeting.invite' AND n.subject_type = 'document' AND n.subject_id = sqlc.arg(document_id)::uuid
  AND n.status = 'unread';

-- MeetingParts are a meeting's parts, in order.
-- name: MeetingParts :many
SELECT * FROM meeting_parts WHERE recording_id = $1 ORDER BY n;

-- NoteMeetingPart records a part the service named: cutting when asked for,
-- queued once handed over. A part already further on is left as it is.
-- name: NoteMeetingPart :exec
INSERT INTO meeting_parts (recording_id, n, status, asked_by, until_s, attempt)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (recording_id, n) DO UPDATE SET
    status = CASE WHEN meeting_parts.status = 'cutting' THEN EXCLUDED.status ELSE meeting_parts.status END,
    asked_by = CASE WHEN EXCLUDED.asked_by <> '' THEN EXCLUDED.asked_by ELSE meeting_parts.asked_by END,
    until_s = CASE WHEN meeting_parts.status = 'cutting' THEN EXCLUDED.until_s ELSE meeting_parts.until_s END,
    updated_at = now();

-- SetMeetingPart records where a part stands with the transcription service.
-- name: SetMeetingPart :exec
UPDATE meeting_parts SET status = $3, job_id = $4, submitted_at = $5, result = $6, error = $7, failures = $8,
    updated_at = now()
WHERE recording_id = $1 AND n = $2;

-- SkipMeetingParts sets aside every part not yet transcribed, or every part:
-- the meeting is transcribed at its end without them.
-- name: SkipMeetingParts :exec
UPDATE meeting_parts SET status = 'skipped', updated_at = now()
WHERE recording_id = $1 AND (status IN ('cutting', 'queued') OR sqlc.arg(all_parts)::boolean);

-- name: MoveMeeting :exec
-- A planned meeting given another time, as the meetings service took it:
-- planned still, or open at once.
UPDATE meetings SET starts_at = @starts_at::timestamptz, opens_at = sqlc.narg(opens_at), status = @status,
    updated_at = now()
WHERE recording_id = @recording_id;

-- name: SetMeetingCheck :exec
-- When the worker next asks after a meeting that was moved.
UPDATE recordings SET check_at = @check_at, updated_at = now()
WHERE id = @id AND status = 'meeting';

-- name: MoveMeetingInvites :execrows
-- The invitations to a meeting that was moved say its new time, and are news
-- again; one dismissed or answered stays as it is.
UPDATE notifications
SET payload = payload || jsonb_build_object('starts_at', @starts_at::timestamptz, 'moved', true),
    status = 'unread', read_at = NULL
WHERE type = 'meeting.invite' AND subject_type = 'document' AND subject_id = @document_id
  AND status IN ('unread', 'read');
