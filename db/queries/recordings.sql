-- Recordings that become raw transcripts. See docs/ingestion.md#recordings.

-- name: CreateRecording :one
INSERT INTO recordings (id, user_id, title, filename, source, expected_bytes)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- CreateWholeRecording records a recording that arrived in one request: its
-- original is kept and its page filed already, so it waits only to be
-- transcribed, or is kept untranscribed.
-- name: CreateWholeRecording :one
INSERT INTO recordings (id, user_id, title, filename, mime_type, source, status, pieces,
                        byte_size, ingestion_id, document_id, attempt, finished_at, connection, cut_short)
VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8, $9, $10, $11, now(), sqlc.narg(connection), sqlc.narg(cut_short))
RETURNING *;

-- name: GetRecording :one
SELECT * FROM recordings WHERE id = $1;

-- name: RecordingForDocument :one
SELECT * FROM recordings WHERE document_id = $1 ORDER BY created_at DESC LIMIT 1;

-- name: RecordingForIngestion :one
SELECT * FROM recordings WHERE ingestion_id = $1 LIMIT 1;

-- name: ListRecordings :many
SELECT * FROM recordings
WHERE user_id = $1
  AND (sqlc.arg(only_uploading)::bool = false OR status = 'uploading')
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: GetRecordingPiece :one
SELECT * FROM recording_pieces WHERE recording_id = $1 AND n = $2;

-- name: RecordingPieces :many
SELECT * FROM recording_pieces WHERE recording_id = $1 ORDER BY n;

-- name: InsertRecordingPiece :exec
INSERT INTO recording_pieces (recording_id, n, storage_key, byte_size, sha256)
VALUES ($1, $2, $3, $4, $5);

-- AddRecordingPiece counts a piece in, only if it is the next one and the
-- recording is still arriving. No row back means another request took that
-- place first, or the upload was finished.
-- name: AddRecordingPiece :execrows
UPDATE recordings SET
    pieces = pieces + 1, byte_size = byte_size + sqlc.arg(byte_size)::bigint,
    mime_type = CASE WHEN sqlc.arg(n)::int = 0 THEN sqlc.arg(mime_type)::text ELSE mime_type END,
    received_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND status = 'uploading' AND pieces = sqlc.arg(n)::int;

-- name: DeleteRecordingPieces :exec
DELETE FROM recording_pieces WHERE recording_id = $1;

-- FinishRecordingUpload hands a recording whose pieces have all arrived to the
-- worker. A second call finds it already handed over and changes nothing.
-- name: FinishRecordingUpload :execrows
UPDATE recordings SET
    status = 'queued', attempt = sqlc.arg(attempt), finished_at = now(),
    check_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND status = 'uploading' AND pieces > 0;

-- name: DeleteRecording :exec
DELETE FROM recordings WHERE id = $1;

-- ClaimRecording takes the recording that has waited longest for the worker:
-- one due for its next step, a meeting still on included, and held by nobody.
-- SKIP LOCKED keeps two replicas from taking the same one; the lease keeps the
-- second from taking it again.
-- name: ClaimRecording :one
UPDATE recordings SET
    worker_id   = sqlc.arg(worker_id),
    lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int),
    updated_at  = now()
WHERE id = (
    SELECT id FROM recordings
    WHERE status IN ('queued','transcribing','meeting') AND check_at <= now()
      AND (lease_until IS NULL OR lease_until < now())
    ORDER BY check_at
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- RenewRecording keeps the lease while a long step -- putting a recording of
-- several gigabytes together, or sending it -- is under way.
-- name: RenewRecording :execrows
UPDATE recordings SET
    lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int), updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id);

-- name: SetRecordingOriginal :exec
UPDATE recordings SET ingestion_id = sqlc.arg(ingestion_id), cut_short = sqlc.narg(cut_short), updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id);

-- name: SetRecordingDocument :exec
UPDATE recordings SET document_id = sqlc.arg(document_id), updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id);

-- StepRecording records where a step left a recording and lets go of it, to be
-- looked at again at check_at.
-- name: StepRecording :execrows
UPDATE recordings SET
    status = sqlc.arg(status), job_id = sqlc.narg(job_id), progress = sqlc.narg(progress),
    error = sqlc.narg(error), failures = sqlc.arg(failures),
    check_at = sqlc.arg(check_at),
    submitted_at = CASE WHEN sqlc.arg(status)::text = 'transcribing' THEN coalesce(submitted_at, now()) ELSE submitted_at END,
    transcribed_at = CASE WHEN sqlc.arg(status)::text = 'done' THEN now() ELSE transcribed_at END,
    worker_id = NULL, lease_until = NULL, updated_at = now()
WHERE id = sqlc.arg(id) AND worker_id = sqlc.arg(worker_id);

-- RequeueRecording is "transcribe it again": a recording that failed, or one
-- kept untranscribed, goes back to the worker under a new attempt.
-- name: RequeueRecording :execrows
UPDATE recordings SET
    status = 'queued', attempt = sqlc.arg(attempt), job_id = NULL, progress = NULL,
    error = NULL, failures = 0, submitted_at = NULL, check_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND status IN ('failed','untranscribed') AND document_id IS NOT NULL;

-- FinishIdleRecordings hands over recordings made in the browser that stopped
-- arriving a long while ago: the tab that made them was closed, or the phone
-- died, and nobody came back to finish them. What arrived is transcribed.
-- name: FinishIdleRecordings :execrows
UPDATE recordings SET
    status = 'queued', attempt = gen_random_uuid(), finished_at = now(), check_at = now(), updated_at = now()
WHERE status = 'uploading' AND source = 'browser' AND pieces > 0
  AND updated_at < now() - make_interval(secs => sqlc.arg(idle_seconds)::int);

-- AbandonedUploads are uploads nobody finished: files part-sent and left, and
-- recordings that never sent a piece.
-- name: AbandonedUploads :many
SELECT id FROM recordings
WHERE status = 'uploading'
  AND (source = 'upload' OR pieces = 0)
  AND updated_at < now() - make_interval(secs => sqlc.arg(idle_seconds)::int)
LIMIT 100;

-- name: SetIngestionDocument :exec
UPDATE ingestions SET document_id = $2, updated_at = now() WHERE id = $1;

-- name: SetIngestionProcessing :exec
UPDATE ingestions SET status = 'processing', error = NULL, updated_at = now() WHERE id = $1;

-- UnfiledRecordings are this person's recordings with no original yet: still
-- arriving, or waiting to be put together. Ingestions cannot list them.
-- name: UnfiledRecordings :many
SELECT * FROM recordings
WHERE user_id = $1 AND ingestion_id IS NULL
ORDER BY created_at DESC
LIMIT sqlc.arg(row_limit);
