-- A person's chat memory (docs/adr/0052).

-- name: GetChatMemory :one
SELECT * FROM chat_memory WHERE person_id = $1;

-- name: EnsureChatMemory :exec
INSERT INTO chat_memory (person_id) VALUES ($1) ON CONFLICT (person_id) DO NOTHING;

-- name: ChatMemoryOwner :one
-- Whose memory a page is, when it is one (docs/adr/0052).
SELECT person_id FROM chat_memory WHERE document_id = sqlc.arg(document_id)::uuid;

-- name: SetChatMemoryDocument :exec
UPDATE chat_memory SET document_id = $2, updated_at = now() WHERE person_id = $1;

-- name: SetChatMemoryOff :exec
UPDATE chat_memory SET off = $2, updated_at = now() WHERE person_id = $1;

-- name: SetChatMemoryNote :exec
UPDATE chat_memory SET note = $2, updated_at = now() WHERE person_id = $1;

-- name: DeleteChatMemory :exec
DELETE FROM chat_memory WHERE person_id = $1;

-- The people a night's run is due for: memory on, active, and something new
-- since their last night and before this one: a message, or a Wrong mark.
-- name: DueChatMemories :many
SELECT m.person_id FROM chat_memory m
JOIN users u ON u.id = m.person_id AND u.is_active AND u.kind = 'person'
WHERE NOT m.off
  AND (m.learned_until IS NULL OR m.learned_until < sqlc.arg(night))
  AND EXISTS (
    SELECT 1 FROM chat_messages cm JOIN chat_conversations c ON c.id = cm.conversation_id
    WHERE c.owner_id = m.person_id AND c.parent_id IS NULL
      AND ((cm.created_at > coalesce(m.learned_until, '-infinity') AND cm.created_at <= sqlc.arg(night))
        OR (cm.wrong_at > coalesce(m.learned_until, '-infinity') AND cm.wrong_at <= sqlc.arg(night)))
  )
ORDER BY m.person_id;

-- Claims a person's night: moves how far it has read to the night, and
-- answers how far it had read before, or no row when another run has it.
-- name: ClaimChatMemoryNight :one
WITH before AS (
    SELECT cmem.person_id, cmem.learned_until FROM chat_memory cmem WHERE cmem.person_id = sqlc.arg(who) FOR UPDATE
)
UPDATE chat_memory m SET learned_until = sqlc.arg(night), updated_at = now()
FROM before
WHERE m.person_id = before.person_id AND (before.learned_until IS NULL OR before.learned_until < sqlc.arg(night))
RETURNING m.person_id, before.learned_until AS since;

-- A person's messages, with the Wrong marks on them, between two times.
-- name: ChatMessagesBetween :many
SELECT cm.id, cm.conversation_id, cm.seq, cm.role, cm.content, cm.created_at, cm.wrong
FROM chat_messages cm JOIN chat_conversations c ON c.id = cm.conversation_id
WHERE c.owner_id = sqlc.arg(person_id) AND c.parent_id IS NULL
  AND ((cm.created_at > sqlc.arg(since) AND cm.created_at <= sqlc.arg(until))
    OR (cm.wrong_at > sqlc.arg(since) AND cm.wrong_at <= sqlc.arg(until)))
ORDER BY cm.conversation_id, cm.seq;

-- name: SetChatMessageWrong :execrows
UPDATE chat_messages cm
SET wrong = sqlc.narg(wrong), wrong_at = CASE WHEN sqlc.narg(wrong)::jsonb IS NULL THEN NULL ELSE now() END
FROM chat_conversations c
WHERE cm.id = sqlc.arg(id) AND c.id = cm.conversation_id AND c.owner_id = sqlc.arg(owner_id) AND cm.role = 'assistant';

-- name: CreateMemoryChatUse :one
INSERT INTO chat_uses (id, person_id, model, purpose) VALUES ($1, $2, $3, 'memory')
RETURNING *;

-- name: SetChatUseChanged :exec
UPDATE chat_uses SET changed = $2 WHERE id = $1;
