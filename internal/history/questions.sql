-- name: InsertUserQuestion :exec
INSERT INTO user_questions (id, run_id, origin, payload) VALUES (?, ?, ?, ?);

-- name: WaitingUserQuestions :many
SELECT q.id, q.payload, r.conversation_id AS owner
FROM user_questions q JOIN runs r ON r.id = q.run_id
WHERE q.closed = 0 AND q.answer IS NULL AND r.outcome IS NULL
AND NOT EXISTS (SELECT 1 FROM recoveries WHERE recoveries.run_id = r.id)
ORDER BY r.started_at, q.id;

-- name: WaitingUserQuestion :one
SELECT q.payload, r.conversation_id AS owner
FROM user_questions q JOIN runs r ON r.id = q.run_id
WHERE q.id = ? AND q.closed = 0 AND q.answer IS NULL AND r.outcome IS NULL
AND NOT EXISTS (SELECT 1 FROM recoveries WHERE recoveries.run_id = r.id);

-- name: AnswerUserQuestion :execrows
UPDATE user_questions SET answer = ?
WHERE user_questions.id = ? AND answer IS NULL AND closed = 0
AND EXISTS (SELECT 1 FROM runs WHERE runs.id = user_questions.run_id AND outcome IS NULL);

-- name: UserQuestionAnswer :one
SELECT answer FROM user_questions WHERE id = ?;

-- name: CloseUserQuestion :exec
UPDATE user_questions SET closed = 1 WHERE id = ? AND answer IS NULL;
