-- name: FindConversation :many
SELECT id FROM conversations
WHERE workspace = sqlc.arg(workspace) AND id >= sqlc.arg(low) AND id < sqlc.arg(high)
ORDER BY id
LIMIT 2;

-- name: GetConversation :one
SELECT * FROM conversations WHERE id = ?;

-- name: ListConversations :many
SELECT c.id, c.updated_at,
       (SELECT r.outcome FROM runs r WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1) AS outcome,
       (SELECT rec.disposition FROM runs r LEFT JOIN recoveries rec ON rec.run_id = r.id
        WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1) AS disposition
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
SELECT r.id, r.outcome, u.content AS prompt, a.content AS answer,
       w.run_id AS work_run_id, w.format, w.retain_context, rec.disposition, snap.content AS snapshot
FROM runs r
JOIN messages u ON u.run_id = r.id AND u.role = 'user'
LEFT JOIN messages a ON a.run_id = r.id AND a.role = 'assistant'
LEFT JOIN work_runs w ON w.run_id = r.id
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN context_snapshots snap ON snap.run_id = r.id
WHERE r.conversation_id = ?
ORDER BY r.seq;

-- name: LatestRun :many
SELECT id FROM runs WHERE conversation_id = ? ORDER BY seq DESC LIMIT 1;

-- name: ClientRequest :many
SELECT r.id, r.conversation_id, r.seq, r.outcome, c.workspace, u.content AS prompt, rec.disposition, w.side_of_run_id,
       w.side_kind, so.conversation_id AS side_of_conversation
FROM work_runs w
JOIN runs r ON r.id = w.run_id
JOIN conversations c ON c.id = r.conversation_id
JOIN messages u ON u.run_id = r.id AND u.role = 'user'
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN runs so ON so.id = w.side_of_run_id
WHERE w.client_request_id = ?;

-- name: InsertWorkRun :exec
INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq,
                       format, retain_context, client_request_id, follows_run_id, side_of_run_id, side_kind)
VALUES (?, ?, ?, 'local', 'user', ?, 'soma', 'running', 1, 1, ?, ?, ?, ?, ?);

-- name: NextRecordSeq :one
UPDATE work_runs SET next_seq = next_seq + 1 WHERE run_id = ?
RETURNING CAST(next_seq - 1 AS INTEGER) AS seq;

-- name: SetWorkState :exec
UPDATE work_runs SET state = sqlc.arg(state) WHERE run_id = sqlc.arg(run_id) AND state IN ('running', 'stopping');

-- name: AcceptCancel :exec
UPDATE work_runs SET state = 'stopping', cancel_accepted_at = coalesce(cancel_accepted_at, sqlc.arg(now))
WHERE run_id = sqlc.arg(run_id) AND state IN ('running', 'stopping');

-- name: InsertGrant :exec
INSERT INTO grants (id, run_id, seq, mode, scope, root, bounded, granter, via, duration, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'cli_flag', 'run', ?);

-- name: InsertRequest :exec
INSERT INTO model_requests (id, run_id, seq, number, started_at) VALUES (?, ?, ?, ?, ?);

-- name: FinishRequest :execrows
UPDATE model_requests
SET finished_at = ?, outcome = ?, upstream = ?, finish_reason = ?,
    input_tokens = ?, output_tokens = ?, cache_read_tokens = ?, cache_write_tokens = ?, aborted = ?
WHERE id = ? AND run_id = ? AND finished_at IS NULL;

-- name: RequestInRun :one
SELECT count(*) FROM model_requests WHERE id = ? AND run_id = ?;

-- name: InsertOperation :exec
INSERT INTO operations (id, run_id, seq, request_id, call_id, tool, decision, grant_id, before_sha256, before_size, started_at,
                        position, args_sha256)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UnsettledDecision :one
SELECT decision FROM operations WHERE id = ? AND run_id = ? AND settled_at IS NULL;

-- name: SettleOperation :execrows
UPDATE operations SET settled_at = ?, outcome = ?, effect = ?, shell_status = ?, exit_code = ?
WHERE id = ? AND run_id = ? AND settled_at IS NULL;

-- name: InsertChange :exec
INSERT INTO workspace_changes (operation_id, run_id, seq, path, created, before_sha256, before_size, after_sha256, after_size)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UnknownOperations :many
SELECT o.run_id, o.id, o.tool
FROM operations o JOIN runs r ON r.id = o.run_id
WHERE r.conversation_id = ? AND (o.effect IS NULL OR o.effect = 'unknown')
ORDER BY r.seq, o.seq;

-- name: FindRun :many
SELECT id FROM runs WHERE id >= sqlc.arg(low) AND id < sqlc.arg(high) ORDER BY id LIMIT 2;

-- name: GetRunRecord :one
SELECT r.id, r.conversation_id, r.started_at, r.finished_at, r.outcome,
       c.workspace, c.endpoint, c.upstream, c.model,
       w.agent_id, w.instance_id, w.computer, w.initiator, w.instruction_seq, w.provider, w.state,
       w.format, w.retain_context, w.client_request_id, w.follows_run_id, w.cancel_accepted_at, w.side_of_run_id, w.side_kind
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
WHERE r.id = ?;

-- name: GetGrant :one
SELECT * FROM grants WHERE run_id = ?;

-- name: ListRequests :many
SELECT * FROM model_requests WHERE run_id = ? ORDER BY seq;

-- name: ListOperations :many
SELECT * FROM operations WHERE run_id = ? ORDER BY seq;

-- name: ListChanges :many
SELECT * FROM workspace_changes WHERE run_id = ? ORDER BY seq;

-- name: PathChanges :many
SELECT wc.run_id, r.conversation_id, wc.operation_id, w.instruction_seq, wc.seq, wc.created,
       wc.after_sha256, wc.after_size, o.settled_at
FROM workspace_changes wc
JOIN runs r ON r.id = wc.run_id
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = wc.run_id
JOIN operations o ON o.id = wc.operation_id
WHERE c.workspace = ? AND wc.path = ?
ORDER BY o.settled_at, r.started_at, wc.seq;

-- name: InsertReplyCall :exec
INSERT INTO reply_calls (request_id, run_id, position, call_id, tool) VALUES (?, ?, ?, ?, ?);

-- name: ListReplyCalls :many
SELECT * FROM reply_calls WHERE run_id = ? ORDER BY request_id, position;

-- name: InsertContextReply :exec
INSERT INTO context_replies (request_id, run_id, text, aborted, calls) VALUES (?, ?, ?, ?, ?);

-- name: ListContextReplies :many
SELECT * FROM context_replies WHERE run_id = ?;

-- name: InsertContextResult :exec
INSERT INTO context_results (operation_id, run_id, content, is_error) VALUES (?, ?, ?, ?);

-- name: ListContextResults :many
SELECT * FROM context_results WHERE run_id = ?;

-- name: GetWorkRun :one
SELECT r.conversation_id, r.outcome, w.format, w.retain_context, w.cancel_accepted_at
FROM runs r JOIN work_runs w ON w.run_id = r.id
WHERE r.id = ?;

-- name: SideTarget :one
SELECT r.conversation_id, r.outcome, c.workspace, c.endpoint, c.upstream, c.model, w.agent_id, w.closing_at,
       EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id) AS decided
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
WHERE r.id = ?;

-- name: UndecidedRuns :many
SELECT r.id, r.conversation_id
FROM runs r
JOIN work_runs w ON w.run_id = r.id
LEFT JOIN recoveries rec ON rec.run_id = r.id
WHERE r.outcome IS NULL AND rec.run_id IS NULL
ORDER BY r.conversation_id, r.seq;

-- name: InsertRecovery :exec
INSERT INTO recoveries (run_id, disposition, confirmed, unknown, not_started, instance_id, decided_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (run_id) DO NOTHING;

-- name: GetRecovery :many
SELECT * FROM recoveries WHERE run_id = ?;

-- name: WorkRunRequest :many
SELECT run_id FROM work_runs WHERE client_request_id = ?;

-- name: SteeringRequest :many
SELECT s.id, s.run_id, s.content FROM steering s WHERE s.client_request_id = ?;

-- name: NextSteeringSeq :one
SELECT CAST(coalesce(max(seq), 0) + 1 AS INTEGER) FROM steering WHERE run_id = ?;

-- name: InsertSteering :exec
INSERT INTO steering (id, run_id, seq, content, client_request_id, accepted_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: GetSteering :one
SELECT s.id, s.run_id, s.seq, s.delivered_request_id, r.conversation_id, r.outcome,
       EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = s.run_id) AS decided
FROM steering s JOIN runs r ON r.id = s.run_id
WHERE s.id = ?;

-- name: PendingSteering :many
SELECT id, seq, content FROM steering WHERE run_id = ? AND delivered_request_id IS NULL ORDER BY seq;

-- name: DeliverSteering :execrows
UPDATE steering SET delivered_request_id = sqlc.arg(request_id), delivered_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND run_id = sqlc.arg(run_id) AND delivered_request_id IS NULL;

-- name: CloseAcceptance :exec
UPDATE work_runs SET closing_at = coalesce(closing_at, sqlc.arg(now)) WHERE run_id = sqlc.arg(run_id);

-- name: RunSteering :many
SELECT id, seq, delivered_request_id FROM steering WHERE run_id = ? ORDER BY seq;

-- name: ConversationSteering :many
SELECT s.id, s.run_id, s.seq, s.content, s.delivered_request_id
FROM steering s JOIN runs r ON r.id = s.run_id
WHERE r.conversation_id = ?
ORDER BY r.seq, s.seq;

-- name: OpenRequests :many
SELECT id FROM model_requests WHERE run_id = ? AND finished_at IS NULL ORDER BY seq;

-- name: OpenOperations :many
SELECT id, tool FROM operations WHERE run_id = ? AND settled_at IS NULL ORDER BY seq;

-- name: InsertSnapshot :exec
INSERT INTO context_snapshots (run_id, content) VALUES (?, ?);

-- name: SnapshotSize :many
SELECT CAST(length(CAST(content AS BLOB)) AS INTEGER) AS size FROM context_snapshots WHERE run_id = ?;
