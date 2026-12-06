-- Audio kept for reading aloud (docs/adr/0054).

-- name: GetSpeechAudio :one
SELECT * FROM speech_audio WHERE key = $1;

-- PutSpeechAudio keeps the audio for a key. When another request kept it
-- first, theirs stands and its storage key comes back, so the caller can
-- delete the bytes it wrote.
-- name: PutSpeechAudio :one
INSERT INTO speech_audio (key, storage_key, content_type, bytes, characters, engine, voice, language)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (key) DO UPDATE SET played_at = now()
RETURNING storage_key;

-- TouchSpeechAudio marks audio as played, at most once an hour.
-- name: TouchSpeechAudio :exec
UPDATE speech_audio SET played_at = now()
WHERE key = $1 AND played_at < now() - interval '1 hour';

-- DeleteSpeechAudioPlayedBefore deletes audio nobody played since the
-- cutoff, a batch at a time, and returns the storage keys of its bytes.
-- name: DeleteSpeechAudioPlayedBefore :many
DELETE FROM speech_audio
WHERE key IN (
    SELECT s.key FROM speech_audio s WHERE s.played_at < sqlc.arg(cutoff)
    ORDER BY s.played_at LIMIT sqlc.arg(row_limit)
)
RETURNING storage_key;

-- GetChatAnswer is one of a person's chat answers, for reading it aloud:
-- nothing when the message is not theirs or not an answer.
-- name: GetChatAnswer :one
SELECT cm.content FROM chat_messages cm
JOIN chat_conversations c ON c.id = cm.conversation_id
WHERE cm.id = sqlc.arg(id) AND c.owner_id = sqlc.arg(owner_id) AND cm.role = 'assistant';

-- DeleteSpeechAudio forgets audio whose bytes are gone, so it is asked for
-- again.
-- name: DeleteSpeechAudio :exec
DELETE FROM speech_audio WHERE key = $1;
