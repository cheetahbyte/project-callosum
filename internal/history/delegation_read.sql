-- name: ConversationDelegations :many
-- Walk by direct parent so reading a child's conversation shows only its own
-- descendants, not its siblings. The prefix keeps each subtree contiguous.
WITH RECURSIVE tree(child_run_id, parent_run_id, depth, sort_key) AS (
    SELECT d.child_run_id, d.parent_run_id, d.depth,
           printf('%020d/%020d-%s', source.seq, d.accepted_at, d.child_run_id)
    FROM runs source
    JOIN delegations d ON d.parent_run_id = source.id
    WHERE source.conversation_id = sqlc.arg(conversation_id)
    UNION ALL
    SELECT d.child_run_id, d.parent_run_id, d.depth,
           tree.sort_key || printf('/%020d-%s', d.accepted_at, d.child_run_id)
    FROM tree
    JOIN delegations d ON d.parent_run_id = tree.child_run_id
)
SELECT tree.child_run_id, tree.parent_run_id, tree.depth, r.conversation_id,
       r.started_at, m.content AS brief, r.outcome, rec.disposition, w.agent_id,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model,
       CAST((SELECT coalesce(sum(coalesce(q.input_tokens, 0) + coalesce(q.output_tokens, 0) + coalesce(q.cache_read_tokens, 0) + coalesce(q.cache_write_tokens, 0)), 0)
             FROM model_requests q WHERE q.run_id = r.id) AS INTEGER) AS tokens
FROM tree
JOIN runs r ON r.id = tree.child_run_id
JOIN work_runs w ON w.run_id = r.id
JOIN conversations c ON c.id = r.conversation_id
LEFT JOIN messages m ON m.run_id = r.id AND m.role = 'user'
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN run_model_targets t ON t.run_id = r.id
ORDER BY tree.sort_key;
