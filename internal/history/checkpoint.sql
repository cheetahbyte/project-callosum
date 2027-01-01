-- name: InsertCheckpoint :exec
INSERT INTO context_checkpoints (conversation_id, through_run_id, summary, created_at) VALUES (?, ?, ?, ?);

-- name: Checkpoints :many
SELECT p.through_run_id, p.summary FROM context_checkpoints p
JOIN runs r ON r.id = p.through_run_id
WHERE p.conversation_id = ? ORDER BY r.seq;
