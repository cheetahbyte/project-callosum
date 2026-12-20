-- name: FindConversation :many
SELECT id FROM conversations
WHERE workspace = sqlc.arg(workspace) AND id >= sqlc.arg(low) AND id < sqlc.arg(high)
ORDER BY id
LIMIT 2;

-- name: GetConversation :one
SELECT * FROM conversations WHERE id = ?;

-- name: ListConversations :many
SELECT c.id, c.updated_at,
       (SELECT r.outcome FROM runs r WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1) AS outcome
FROM conversations c
WHERE c.workspace = ?
ORDER BY c.activity DESC;

-- name: NextActivity :one
SELECT CAST(coalesce(max(activity), 0) + 1 AS INTEGER) FROM conversations;

-- name: InsertConversation :exec
INSERT INTO conversations (id, workspace, endpoint, upstream, model, created_at, updated_at, activity)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: TouchConversation :exec
UPDATE conversations SET updated_at = ?, activity = ? WHERE id = ?;

-- name: NextRunSeq :one
SELECT CAST(coalesce(max(seq), 0) + 1 AS INTEGER) FROM runs WHERE conversation_id = ?;

-- name: NextMessageSeq :one
SELECT CAST(coalesce(max(seq), 0) + 1 AS INTEGER) FROM messages WHERE conversation_id = ?;

-- name: InsertRun :exec
INSERT INTO runs (id, conversation_id, seq, started_at) VALUES (?, ?, ?, ?);

-- name: FinishRun :execrows
UPDATE runs SET outcome = ?, finished_at = ? WHERE id = ? AND outcome IS NULL;

-- name: InsertMessage :exec
INSERT INTO messages (conversation_id, seq, run_id, role, content, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListTurns :many
SELECT r.outcome, u.content AS prompt, a.content AS answer
FROM runs r
JOIN messages u ON u.run_id = r.id AND u.role = 'user'
LEFT JOIN messages a ON a.run_id = r.id AND a.role = 'assistant'
WHERE r.conversation_id = ?
ORDER BY r.seq;
