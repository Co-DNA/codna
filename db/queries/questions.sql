-- Questions put to people (docs/adr/0045): asked with the answers people may
-- give, answered once by someone it reached, and handed back to whoever
-- asked. See internal/question.

-- name: CreateQuestion :one
INSERT INTO questions (
    id, asked_by, automation_id, via, put_to, excluded, body, draft, answers, shown,
    due_at, remind_at, data, then_value, then_step
) VALUES (
    sqlc.arg(id), sqlc.narg(asked_by), sqlc.narg(automation_id), sqlc.narg(via), sqlc.arg(put_to),
    sqlc.arg(excluded)::uuid[], sqlc.arg(body), sqlc.narg(draft), sqlc.arg(answers), sqlc.arg(shown),
    sqlc.narg(due_at), sqlc.narg(remind_at), sqlc.narg(data), sqlc.narg(then_value), sqlc.narg(then_step)
)
RETURNING *;

-- AddQuestionRecipients records whom a question reached when it was put:
-- who may answer it, and in whose inbox it waits.
-- name: AddQuestionRecipients :exec
INSERT INTO question_recipients (question_id, user_id)
SELECT sqlc.arg(question_id)::uuid, unnest(sqlc.arg(user_ids)::uuid[])
ON CONFLICT DO NOTHING;

-- QuestionDetail is one question with the names around it: who asked, the
-- automation whose script asked and its owner, and who ended it.
-- name: QuestionDetail :one
SELECT q.*,
       COALESCE(a.name, '') AS asker_name, COALESCE(a.email, '') AS asker_email,
       COALESCE(ag.slug, '') AS asker_agent,
       COALESCE(au.name, '') AS automation_name, au.owner_id AS automation_owner,
       COALESCE(e.name, '') AS ended_by_name, COALESCE(e.email, '') AS ended_by_email
FROM questions q
LEFT JOIN users a ON a.id = q.asked_by
LEFT JOIN agents ag ON ag.user_id = q.asked_by
LEFT JOIN automations au ON au.id = q.automation_id
LEFT JOIN users e ON e.id = q.ended_by
WHERE q.id = $1;

-- QuestionsForRecipient is what was put to one person, waiting ones first,
-- newest first: their inbox, and what they answered.
-- name: QuestionsForRecipient :many
SELECT q.*,
       COALESCE(a.name, '') AS asker_name, COALESCE(a.email, '') AS asker_email,
       COALESCE(ag.slug, '') AS asker_agent,
       COALESCE(au.name, '') AS automation_name, au.owner_id AS automation_owner,
       COALESCE(e.name, '') AS ended_by_name, COALESCE(e.email, '') AS ended_by_email
FROM questions q
JOIN question_recipients r ON r.question_id = q.id AND r.user_id = sqlc.arg(user_id)
LEFT JOIN users a ON a.id = q.asked_by
LEFT JOIN agents ag ON ag.user_id = q.asked_by
LEFT JOIN automations au ON au.id = q.automation_id
LEFT JOIN users e ON e.id = q.ended_by
WHERE (sqlc.narg(status)::text IS NULL OR q.status = sqlc.narg(status))
ORDER BY (q.status = 'waiting') DESC, q.created_at DESC
LIMIT sqlc.arg(row_limit);

-- QuestionsAskedBy is what one person or agent asked, their automations'
-- questions included, waiting ones first, newest first.
-- name: QuestionsAskedBy :many
SELECT q.*,
       COALESCE(a.name, '') AS asker_name, COALESCE(a.email, '') AS asker_email,
       COALESCE(ag.slug, '') AS asker_agent,
       COALESCE(au.name, '') AS automation_name, au.owner_id AS automation_owner,
       COALESCE(e.name, '') AS ended_by_name, COALESCE(e.email, '') AS ended_by_email
FROM questions q
LEFT JOIN users a ON a.id = q.asked_by
LEFT JOIN agents ag ON ag.user_id = q.asked_by
LEFT JOIN automations au ON au.id = q.automation_id
LEFT JOIN users e ON e.id = q.ended_by
WHERE q.asked_by = sqlc.arg(asked_by)
  AND (sqlc.narg(status)::text IS NULL OR q.status = sqlc.narg(status))
ORDER BY (q.status = 'waiting') DESC, q.created_at DESC
LIMIT sqlc.arg(row_limit);

-- name: GetQuestionRow :one
SELECT * FROM questions WHERE id = $1;

-- name: QuestionRecipientIDs :many
SELECT user_id FROM question_recipients WHERE question_id = $1;

-- name: IsQuestionRecipient :one
SELECT EXISTS (SELECT 1 FROM question_recipients WHERE question_id = $1 AND user_id = $2);

-- WaitingQuestionCount is how many of one asker's questions wait, in all:
-- capped, as an inbox that fills up gets ignored.
-- name: WaitingQuestionCount :one
SELECT count(*)::int FROM questions WHERE asked_by = $1 AND status = 'waiting';

-- WaitingQuestionCountTo is how many of one asker's waiting questions were
-- put to one person or group, as written in put_to.
-- name: WaitingQuestionCountTo :one
SELECT count(*)::int FROM questions
WHERE asked_by = sqlc.arg(asked_by) AND status = 'waiting'
  AND put_to @> jsonb_build_array(sqlc.arg(target)::text);

-- WaitingQuestionsFor is how many questions wait on one person: the inbox
-- badge's count.
-- name: WaitingQuestionsFor :one
SELECT count(*)::int FROM questions q
JOIN question_recipients r ON r.question_id = q.id
WHERE r.user_id = $1 AND q.status = 'waiting';

-- AnswerQuestion records the one answer. Only the first wins: a second finds
-- the question no longer waiting, and changes nothing. One past its due time
-- is not answered, even before the sweep expires it.
-- name: AnswerQuestion :one
UPDATE questions SET
    status = 'answered', answer = sqlc.arg(answer), comment = sqlc.narg(comment),
    answer_draft = sqlc.narg(answer_draft), ended_by = sqlc.arg(ended_by), ended_at = now()
WHERE id = sqlc.arg(id) AND status = 'waiting' AND (due_at IS NULL OR due_at > now())
RETURNING *;

-- name: WithdrawQuestion :one
UPDATE questions SET status = 'withdrawn', ended_by = sqlc.narg(ended_by), ended_at = now()
WHERE id = sqlc.arg(id) AND status = 'waiting'
RETURNING *;

-- ExpireDueQuestion ends one question whose due time has passed, claimed so
-- no other process ends it too.
-- name: ExpireDueQuestion :one
UPDATE questions SET status = 'expired', ended_at = now()
WHERE id = (
    SELECT id FROM questions
    WHERE status = 'waiting' AND due_at <= now()
    ORDER BY due_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING *;

-- ClaimQuestionReminder takes one question whose reminder is due, marking
-- it reminded so it is reminded once.
-- name: ClaimQuestionReminder :one
UPDATE questions SET reminded_at = now()
WHERE id = (
    SELECT id FROM questions
    WHERE status = 'waiting' AND reminded_at IS NULL AND remind_at <= now()
      AND (due_at IS NULL OR due_at > now())
    ORDER BY remind_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
RETURNING *;

-- SetQuestionNext records what an asking script's next step came to: the run
-- it started, or why none ran.
-- name: SetQuestionNext :exec
UPDATE questions SET next_run_id = sqlc.narg(next_run_id), then_note = sqlc.narg(then_note)
WHERE id = sqlc.arg(id);

-- WithdrawQuestionsOfAutomation takes back an automation's waiting questions
-- when it is deleted: nothing is left to hear their answers.
-- name: WithdrawQuestionsOfAutomation :exec
UPDATE questions SET status = 'withdrawn', ended_at = now()
WHERE automation_id = $1 AND status = 'waiting';

-- WithdrawQuestionsAskedBy takes back what someone who is leaving asked: a
-- person deactivated, an agent disabled or deleted.
-- name: WithdrawQuestionsAskedBy :exec
UPDATE questions SET status = 'withdrawn', ended_at = now()
WHERE asked_by = $1 AND status = 'waiting';

-- RemoveWaitingQuestionRecipient takes someone who is leaving off the
-- questions still waiting on them. What they answered stays theirs.
-- name: RemoveWaitingQuestionRecipient :exec
DELETE FROM question_recipients r USING questions q
WHERE r.question_id = q.id AND q.status = 'waiting' AND r.user_id = $1;

-- DueQuestionsWithNobodyLeft makes a waiting question that nobody is left to
-- answer due now, so the sweep expires it and its asker hears so, as for any
-- question that ran out of time.
-- name: DueQuestionsWithNobodyLeft :exec
UPDATE questions q SET due_at = now()
WHERE q.status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM question_recipients r WHERE r.question_id = q.id);
