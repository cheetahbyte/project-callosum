-- name: SideChatParents :many
SELECT r.conversation_id, parent.conversation_id AS parent_id
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
JOIN runs parent ON parent.id = w.side_of_run_id
WHERE c.workspace = ? AND r.seq = 1 AND w.side_kind = 'follow_up';
