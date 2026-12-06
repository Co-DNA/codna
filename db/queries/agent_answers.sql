-- An agent account's answers (docs/adr/0045, step 3): the connection they
-- are posted to, and each post.

-- name: GetAgentAnswers :one
SELECT aa.agent_id, aa.connection_id, aa.set_by, aa.by_management, aa.set_at,
       COALESCE(u.name, '') AS set_by_name, COALESCE(u.email, '') AS set_by_email
FROM agent_answers aa
LEFT JOIN users u ON u.id = aa.set_by
WHERE aa.agent_id = $1;

-- name: SetAgentAnswers :exec
INSERT INTO agent_answers (agent_id, connection_id, set_by, by_management)
VALUES ($1, $2, sqlc.narg(set_by), $3)
ON CONFLICT (agent_id) DO UPDATE SET
    connection_id = EXCLUDED.connection_id, set_by = EXCLUDED.set_by,
    by_management = EXCLUDED.by_management, set_at = now();

-- name: ClearAgentAnswers :exec
DELETE FROM agent_answers WHERE agent_id = $1;

-- A post recorded with the question's end. One refused before it was sent
-- (whoever set the connection may no longer lend it) is recorded failed.
-- name: CreateQuestionDelivery :exec
INSERT INTO question_deliveries (
    id, question_id, agent_id, connection_id, connection, payload, status, last_error, finished_at
) VALUES (
    $1, $2, $3, sqlc.narg(connection_id), $4, $5, $6, sqlc.narg(last_error),
    CASE WHEN $6 = 'queued' THEN NULL ELSE now() END
)
ON CONFLICT (question_id) DO NOTHING;

-- name: GetQuestionDelivery :one
SELECT * FROM question_deliveries WHERE id = $1;

-- name: FinishQuestionDelivery :exec
UPDATE question_deliveries SET
    status = sqlc.arg(status), attempts = sqlc.arg(attempts),
    last_error = sqlc.narg(last_error), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'queued';

-- name: QuestionDeliveryAttemptFailed :exec
UPDATE question_deliveries SET attempts = sqlc.arg(attempts), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND status = 'queued';

-- The questions an agent asked, waiting ones first, newest first, each with
-- how its answer was posted, if it was.
-- name: AgentAskedQuestions :many
SELECT q.id, q.body, q.status, q.answer, q.put_to, q.created_at, q.ended_at,
       COALESCE(e.name, '') AS ended_by_name, COALESCE(e.email, '') AS ended_by_email,
       d.status AS delivery_status, d.connection AS delivery_connection,
       d.attempts AS delivery_attempts, d.last_error AS delivery_error,
       d.finished_at AS delivery_finished_at
FROM questions q
LEFT JOIN users e ON e.id = q.ended_by
LEFT JOIN question_deliveries d ON d.question_id = q.id
WHERE q.asked_by = $1 AND q.automation_id IS NULL
ORDER BY (q.status = 'waiting') DESC, q.created_at DESC
LIMIT sqlc.arg(row_limit);
