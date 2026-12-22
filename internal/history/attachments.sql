-- name: InsertRunAttachment :exec
INSERT INTO run_attachments (run_id, position, sha256, name, mime, size) VALUES (?, ?, ?, ?, ?, ?);

-- name: RunAttachments :many
SELECT * FROM run_attachments WHERE run_id = ? ORDER BY position;

-- name: ConversationAttachments :many
SELECT a.* FROM run_attachments a
JOIN runs r ON r.id = a.run_id
WHERE r.conversation_id = ?
ORDER BY a.run_id, a.position;
