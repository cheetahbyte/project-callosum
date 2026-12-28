-- name: InsertRunAttachment :exec
INSERT INTO run_attachments (run_id, position, sha256, name, mime, size) VALUES (?, ?, ?, ?, ?, ?);

-- name: RunAttachments :many
SELECT * FROM run_attachments WHERE run_id = ? ORDER BY position;

-- name: ConversationAttachments :many
SELECT a.* FROM run_attachments a
JOIN runs r ON r.id = a.run_id
WHERE r.conversation_id = ?
ORDER BY a.run_id, a.position;

-- name: ReplyFileRun :one
SELECT g.mode, CAST(r.outcome IS NOT NULL OR rec.run_id IS NOT NULL AS INTEGER) AS ended,
       (SELECT count(*) FROM run_reply_files f WHERE f.run_id = r.id) AS files
FROM runs r
JOIN grants g ON g.run_id = r.id
LEFT JOIN recoveries rec ON rec.run_id = r.id
WHERE r.id = ?;

-- name: InsertReplyFile :exec
INSERT INTO run_reply_files (run_id, position, sha256, name, mime, size) VALUES (?, ?, ?, ?, ?, ?);

-- name: ConversationReplyFiles :many
SELECT f.* FROM run_reply_files f
JOIN runs r ON r.id = f.run_id
WHERE r.conversation_id = ?
ORDER BY f.run_id, f.position;

-- name: ReplyFile :one
SELECT f.* FROM run_reply_files f
JOIN runs r ON r.id = f.run_id
WHERE r.conversation_id = ? AND f.run_id = ? AND f.position = ?;
