-- A person's chat (docs/adr/0050): conversations, their messages, what each
-- message cost, and people's own budgets.

-- A person's latest open conversation: the one a client that knows of only
-- one means (docs/adr/0070).
-- name: OpenChatConversation :one
SELECT * FROM chat_conversations WHERE owner_id = $1 AND closed_at IS NULL AND parent_id IS NULL
ORDER BY updated_at DESC, id DESC
LIMIT 1;

-- A person's open conversations, the latest first (docs/adr/0070).
-- name: OpenChatConversations :many
SELECT * FROM chat_conversations WHERE owner_id = $1 AND closed_at IS NULL AND parent_id IS NULL
ORDER BY updated_at DESC, id DESC
LIMIT 50;

-- A conversation just opened for a message that could not start, gone
-- again: one with any message in it stays.
-- name: DeleteEmptyChatConversation :exec
DELETE FROM chat_conversations c WHERE c.id = $1
  AND NOT EXISTS (SELECT 1 FROM chat_messages m WHERE m.conversation_id = c.id);

-- name: CountOpenChatConversations :one
SELECT count(*)::int FROM chat_conversations WHERE owner_id = $1 AND closed_at IS NULL AND parent_id IS NULL;

-- name: CreateChatConversation :one
INSERT INTO chat_conversations (id, owner_id) VALUES ($1, $2)
RETURNING *;

-- name: GetChatConversation :one
SELECT * FROM chat_conversations WHERE id = $1 AND owner_id = $2;

-- name: LockChatConversation :one
SELECT * FROM chat_conversations WHERE id = $1 FOR UPDATE;

-- name: SetChatConversationWaiting :exec
UPDATE chat_conversations SET waiting = sqlc.narg(waiting), updated_at = now() WHERE id = sqlc.arg(id);

-- name: SetChatConversationTitle :exec
UPDATE chat_conversations SET title = sqlc.arg(title) WHERE id = sqlc.arg(id) AND title = '';

-- name: CloseChatConversation :execrows
UPDATE chat_conversations SET closed_at = now(), waiting = NULL
WHERE id = $1 AND owner_id = $2 AND closed_at IS NULL;

-- name: ClosedChatConversations :many
SELECT id, title, created_at, closed_at FROM chat_conversations
WHERE owner_id = $1 AND closed_at IS NOT NULL AND parent_id IS NULL
ORDER BY closed_at DESC
LIMIT 50;

-- A closed conversation goes 90 days after it closed (docs/adr/0050).
-- name: DeleteChatConversationsClosedBefore :execrows
DELETE FROM chat_conversations WHERE closed_at IS NOT NULL AND closed_at < sqlc.arg(before);

-- A person who leaves takes their conversations with them.
-- name: DeleteChatConversationsOf :execrows
DELETE FROM chat_conversations WHERE owner_id = $1;

-- name: ChatMessages :many
SELECT * FROM chat_messages WHERE conversation_id = $1 ORDER BY seq;

-- name: AddChatMessage :one
INSERT INTO chat_messages (id, conversation_id, seq, role, content, model, context)
VALUES (sqlc.arg(id), sqlc.arg(conversation_id),
        (SELECT coalesce(max(seq), 0) + 1 FROM chat_messages WHERE conversation_id = sqlc.arg(conversation_id)),
        sqlc.arg(role), sqlc.arg(content), sqlc.arg(model), sqlc.narg(context))
RETURNING *;

-- name: CreateChatUse :one
INSERT INTO chat_uses (id, person_id, model, conversation_id, own_key)
VALUES ($1, $2, $3, sqlc.narg(conversation_id), sqlc.arg(own_key))
RETURNING *;

-- What a conversation's answers cost, for a sub-session's cap.
-- name: ChatSpentIn :one
SELECT coalesce(sum(cost_micros), 0)::bigint FROM chat_uses WHERE conversation_id = $1;

-- What one call to the model added to a message's use.
-- name: AddToChatUse :exec
UPDATE chat_uses SET
    calls = calls + 1,
    tokens_in = tokens_in + sqlc.arg(tokens_in),
    tokens_out = tokens_out + sqlc.arg(tokens_out),
    cost_micros = cost_micros + sqlc.arg(cost_micros)
WHERE id = sqlc.arg(id);

-- name: AddChatUseTool :exec
UPDATE chat_uses SET tools = array_append(tools, sqlc.arg(tool)::text) WHERE id = sqlc.arg(id);

-- name: FinishChatUse :exec
UPDATE chat_uses SET status = sqlc.arg(status), error = sqlc.narg(error), finished_at = now()
WHERE id = sqlc.arg(id);

-- What a person's chat cost their budget since a time: not what ran on
-- their own key (docs/adr/0071).
-- name: ChatSpentBy :one
SELECT coalesce(sum(cost_micros), 0)::bigint FROM chat_uses
WHERE person_id = sqlc.arg(person_id) AND created_at >= sqlc.arg(since) AND NOT own_key;

-- What everyone's chat cost since a time, by person, for management.
-- name: ChatSpentByPersonSince :many
SELECT person_id, count(*)::int AS messages, coalesce(sum(cost_micros), 0)::bigint AS cost_micros
FROM chat_uses WHERE created_at >= sqlc.arg(since) AND NOT own_key
GROUP BY person_id;

-- name: ChatBudget :one
SELECT * FROM chat_budgets WHERE person_id = $1;

-- name: SetChatBudget :exec
INSERT INTO chat_budgets (person_id, budget_cents) VALUES ($1, $2)
ON CONFLICT (person_id) DO UPDATE SET budget_cents = EXCLUDED.budget_cents, updated_at = now();

-- name: DeleteChatBudget :execrows
DELETE FROM chat_budgets WHERE person_id = $1;

-- name: ChatBudgets :many
SELECT b.person_id, b.budget_cents, b.updated_at, u.email, u.name
FROM chat_budgets b JOIN users u ON u.id = b.person_id
ORDER BY u.email;

-- A person's groups that have a chat model or budget, by name.
-- name: ChatGroupsOf :many
SELECT g.id, g.slug, g.name, c.model, c.budget_cents
FROM group_members m
JOIN groups g ON g.id = m.group_id
JOIN chat_groups c ON c.group_id = g.id
WHERE m.user_id = sqlc.arg(person_id)
ORDER BY g.name, g.slug;

-- Every group, with its chat model and budget where it has them, and how
-- many people are in it.
-- name: ChatGroups :many
SELECT g.id, g.slug, g.name, c.model, c.budget_cents,
    (SELECT count(*) FROM group_members m JOIN users u ON u.id = m.user_id
     WHERE m.group_id = g.id AND u.kind = 'person')::int AS members
FROM groups g
LEFT JOIN chat_groups c ON c.group_id = g.id
ORDER BY g.name, g.slug;

-- What each group's members' chats cost since a time: a person in two
-- groups is counted in both.
-- name: ChatSpentByGroupSince :many
SELECT m.group_id, count(u.id)::int AS messages, coalesce(sum(u.cost_micros), 0)::bigint AS cost_micros
FROM chat_uses u
JOIN group_members m ON m.user_id = u.person_id
WHERE u.created_at >= sqlc.arg(since) AND NOT u.own_key
GROUP BY m.group_id;

-- What everyone's chat cost since a time, by person and model.
-- name: ChatSpentByPersonModelSince :many
SELECT c.person_id, usr.email, usr.name, c.model, count(*)::int AS messages,
    coalesce(sum(c.tokens_in), 0)::bigint AS tokens_in, coalesce(sum(c.tokens_out), 0)::bigint AS tokens_out,
    coalesce(sum(c.cost_micros), 0)::bigint AS cost_micros
FROM chat_uses c
JOIN users usr ON usr.id = c.person_id
WHERE c.created_at >= sqlc.arg(since)
GROUP BY c.person_id, usr.email, usr.name, c.model
ORDER BY usr.email, c.model;

-- name: SetChatGroup :exec
INSERT INTO chat_groups (group_id, model, budget_cents) VALUES (sqlc.arg(group_id), sqlc.narg(model), sqlc.narg(budget_cents))
ON CONFLICT (group_id) DO UPDATE SET model = EXCLUDED.model, budget_cents = EXCLUDED.budget_cents, updated_at = now();

-- name: DeleteChatGroup :execrows
DELETE FROM chat_groups WHERE group_id = $1;

/* An answer runs on the server, under a lease (docs/adr/0070). */

-- Takes a conversation for an answer: only when no answer runs in it, or the
-- one that did has lost its lease.
-- name: ClaimChatRun :one
UPDATE chat_conversations SET
    state = 'working', state_reason = '', stop_requested = false,
    lease_holder = sqlc.arg(holder)::text, lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int),
    updated_at = now()
WHERE id = sqlc.arg(id) AND closed_at IS NULL
  AND (state <> 'working' OR lease_until IS NULL OR lease_until < now())
RETURNING *;

-- Holds a person's claims one at a time, until the transaction ends, so the
-- count of their answers running is not raced past MaxAnswering.
-- name: LockChatOwner :exec
SELECT pg_advisory_xact_lock(hashtextextended('chat:' || sqlc.arg(owner_id)::text, 0));

-- How many of a person's conversations are answering now, besides one.
-- name: CountChatsAnswering :one
SELECT count(*)::int FROM chat_conversations
WHERE owner_id = sqlc.arg(owner_id) AND id <> sqlc.arg(besides) AND closed_at IS NULL
  AND parent_id IS NULL AND state = 'working' AND lease_until >= now();

-- How many of a person's sub-sessions are working now, besides one.
-- name: CountSubSessionsWorking :one
SELECT count(*)::int FROM chat_conversations
WHERE owner_id = sqlc.arg(owner_id) AND id <> sqlc.arg(besides) AND closed_at IS NULL
  AND parent_id IS NOT NULL AND state = 'working' AND lease_until >= now();

-- Keeps the lease while the answer runs, and says whether Stop was pressed
-- meanwhile. No row: the lease went to another process.
-- name: RenewChatRun :one
UPDATE chat_conversations SET lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int)
WHERE id = sqlc.arg(id) AND lease_holder = sqlc.arg(holder)::text AND state = 'working'
RETURNING stop_requested;

-- Ends an answer: the state it ended in, and why.
-- name: FinishChatRun :exec
UPDATE chat_conversations SET
    state = sqlc.arg(state), state_reason = sqlc.arg(reason),
    lease_holder = NULL, lease_until = NULL, stop_requested = false, updated_at = now()
WHERE id = sqlc.arg(id) AND lease_holder = sqlc.arg(holder)::text;

-- Stop pressed on an answer this process does not run.
-- name: RequestChatStop :execrows
UPDATE chat_conversations SET stop_requested = true
WHERE id = sqlc.arg(id) AND owner_id = sqlc.arg(owner_id) AND state = 'working';

-- name: SeeChatConversation :execrows
UPDATE chat_conversations SET seen_at = now()
WHERE id = sqlc.arg(id) AND owner_id = sqlc.arg(owner_id);

-- Answers whose process went without finishing them: a restart, a crash.
-- name: FailLostChatRuns :execrows
UPDATE chat_conversations SET
    state = 'failed', state_reason = sqlc.arg(reason),
    lease_holder = NULL, lease_until = NULL, stop_requested = false, updated_at = now()
WHERE state = 'working' AND lease_until < now();

-- The place of a conversation's last message, 0 when it has none.
-- name: LastChatMessageSeq :one
SELECT coalesce(max(seq), 0)::int FROM chat_messages WHERE conversation_id = $1;

-- Sub-sessions (docs/adr/0070, phase 3).

-- name: CreateSubSession :one
INSERT INTO chat_conversations (id, owner_id, parent_id, name, title, mode, cap_micros)
VALUES (sqlc.arg(id), sqlc.arg(owner_id), sqlc.arg(parent_id), sqlc.arg(name), sqlc.arg(title), sqlc.arg(mode), sqlc.arg(cap_micros))
RETURNING *;

-- A conversation's sub-sessions, in the order they started.
-- name: SubSessions :many
SELECT * FROM chat_conversations WHERE parent_id = $1 ORDER BY created_at, id;

-- A person's open sub-sessions, for the list of open conversations.
-- name: OpenSubSessions :many
SELECT * FROM chat_conversations WHERE owner_id = $1 AND parent_id IS NOT NULL AND closed_at IS NULL
ORDER BY created_at, id;

-- name: SetChatReport :exec
UPDATE chat_conversations SET report = $2 WHERE id = $1;

-- name: AllowSubSessions :exec
UPDATE chat_conversations SET spawn_ok = true WHERE id = $1;

-- A conversation's sub-sessions closed with it.
-- name: CloseSubSessions :exec
UPDATE chat_conversations SET closed_at = now(), waiting = NULL
WHERE parent_id = $1 AND closed_at IS NULL;

-- Takes a conversation whose sub-sessions have reported, to go on: as
-- ClaimChatRun, without counting the person's answers running.
-- name: ResumeChatRun :one
UPDATE chat_conversations SET
    state = 'working', state_reason = '', stop_requested = false,
    lease_holder = sqlc.arg(holder)::text, lease_until = now() + make_interval(secs => sqlc.arg(lease_seconds)::int),
    updated_at = now()
WHERE id = sqlc.arg(id) AND closed_at IS NULL AND state = 'waiting_sessions'
RETURNING *;

-- Ends a conversation's wait for its sub-sessions, stopped by its person.
-- name: StopChatWait :execrows
UPDATE chat_conversations SET state = 'stopped', state_reason = sqlc.arg(reason), waiting = NULL, updated_at = now()
WHERE id = sqlc.arg(id) AND owner_id = sqlc.arg(owner_id) AND state = 'waiting_sessions';

-- A conversation that came from somewhere other than the person's chat
-- (docs/adr/0070, phase 4): the holder of an AI tool's sessions, or a fork.
-- name: CreateChatConversationFrom :one
INSERT INTO chat_conversations (id, owner_id, title, origin)
VALUES (sqlc.arg(id), sqlc.arg(owner_id), sqlc.arg(title), sqlc.arg(origin))
RETURNING *;

-- The person's open conversation from origin, the latest.
-- name: OpenChatConversationFrom :one
SELECT * FROM chat_conversations
WHERE owner_id = sqlc.arg(owner_id) AND origin = sqlc.arg(origin) AND closed_at IS NULL AND parent_id IS NULL
ORDER BY created_at DESC LIMIT 1;

-- A message copied into a fork, as it was.
-- name: CopyChatMessage :exec
INSERT INTO chat_messages (id, conversation_id, seq, role, content, model, context)
VALUES (sqlc.arg(id), sqlc.arg(conversation_id), sqlc.arg(seq), sqlc.arg(role), sqlc.arg(content), sqlc.arg(model), sqlc.narg(context));

-- A holder's sub-session that ended and was seen, closed to make room.
-- name: CloseChatSub :exec
UPDATE chat_conversations SET closed_at = now() WHERE id = $1 AND parent_id IS NOT NULL;
