-- name: FindConversation :many
SELECT id FROM conversations
WHERE workspace = sqlc.arg(workspace) AND id >= sqlc.arg(low) AND id < sqlc.arg(high)
ORDER BY id
LIMIT 2;

-- name: LatestConversationTarget :one
SELECT c.workspace, c.endpoint, CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, CAST(coalesce(t.effort, '') AS TEXT) AS effort,
       CAST(coalesce(t.context_window, 0) AS INTEGER) AS context_window
FROM conversations c
LEFT JOIN runs r ON r.conversation_id = c.id
    AND NOT EXISTS (SELECT 1 FROM project_session_replies sr WHERE sr.run_id = r.id)
LEFT JOIN run_model_targets t ON t.run_id = r.id
WHERE c.id = ? ORDER BY r.seq DESC LIMIT 1;

-- name: ListConversations :many
SELECT c.id, c.updated_at,
       (SELECT r.outcome FROM runs r WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1) AS outcome,
       (SELECT rec.disposition FROM runs r LEFT JOIN recoveries rec ON rec.run_id = r.id
        WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1) AS disposition
FROM conversations c
WHERE c.workspace = ?
ORDER BY c.activity DESC;

-- name: ListConversationWorkspaces :many
SELECT DISTINCT workspace FROM conversations;

-- name: SaveConversationTitle :exec
INSERT INTO conversation_titles(conversation_id, title) VALUES (?, ?)
ON CONFLICT(conversation_id) DO NOTHING;

-- name: ListThreadPrompts :many
SELECT c.id, c.updated_at, latest.outcome, rec.disposition,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM assistant_work a WHERE a.run_id = initial.id)
                 THEN '' ELSE coalesce(m.content, '') END AS TEXT) AS first_prompt,
       CAST(CASE WHEN settings.launch_choice = 'assistant conversation' THEN ''
                 ELSE coalesce(linked.work_id, pending.work_id, '') END AS TEXT) AS assignment_id,
       CAST(coalesce(settings.name, '') AS TEXT) AS name,
       CAST(coalesce(titles.title, '') AS TEXT) AS generated_title
FROM conversations c
LEFT JOIN conversation_settings settings ON settings.conversation_id = c.id
LEFT JOIN conversation_titles titles ON titles.conversation_id = c.id
LEFT JOIN runs initial ON initial.conversation_id = c.id AND initial.seq = 1
LEFT JOIN messages m ON m.run_id = initial.id AND m.role = 'user'
LEFT JOIN work_runs w ON w.run_id = initial.id
LEFT JOIN project_agent_runs linked ON linked.run_id = initial.id
LEFT JOIN project_agent_runs pending ON pending.request_id = w.client_request_id
LEFT JOIN runs latest ON latest.id = (SELECT r.id FROM runs r WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1)
LEFT JOIN recoveries rec ON rec.run_id = latest.id
WHERE c.workspace = ?
  AND NOT EXISTS (SELECT 1 FROM delegations d WHERE d.child_run_id = initial.id);

-- name: ListThreadPromptsPage :many
-- activity is unique and grows with each use, so it is a stable position.
SELECT c.id, c.updated_at, c.activity, latest.outcome, rec.disposition,
       CAST(CASE WHEN EXISTS (SELECT 1 FROM assistant_work a WHERE a.run_id = initial.id)
                 THEN '' ELSE coalesce(m.content, '') END AS TEXT) AS first_prompt,
       CAST(CASE WHEN settings.launch_choice = 'assistant conversation' THEN ''
                 ELSE coalesce(linked.work_id, pending.work_id, '') END AS TEXT) AS assignment_id,
       CAST(coalesce(settings.name, '') AS TEXT) AS name,
       CAST(coalesce(titles.title, '') AS TEXT) AS generated_title
FROM conversations c
LEFT JOIN conversation_settings settings ON settings.conversation_id = c.id
LEFT JOIN conversation_titles titles ON titles.conversation_id = c.id
LEFT JOIN runs initial ON initial.conversation_id = c.id AND initial.seq = 1
LEFT JOIN messages m ON m.run_id = initial.id AND m.role = 'user'
LEFT JOIN work_runs w ON w.run_id = initial.id
LEFT JOIN project_agent_runs linked ON linked.run_id = initial.id
LEFT JOIN project_agent_runs pending ON pending.request_id = w.client_request_id
LEFT JOIN runs latest ON latest.id = (SELECT r.id FROM runs r WHERE r.conversation_id = c.id ORDER BY r.seq DESC LIMIT 1)
LEFT JOIN recoveries rec ON rec.run_id = latest.id
WHERE c.workspace = sqlc.arg(workspace) AND c.activity < sqlc.arg(before)
  AND NOT EXISTS (SELECT 1 FROM delegations d WHERE d.child_run_id = initial.id)
ORDER BY c.activity DESC LIMIT sqlc.arg(page_size);

-- name: NextActivity :one
SELECT CAST(coalesce(max(activity), 0) + 1 AS INTEGER) FROM conversations;

-- name: InsertConversation :exec
INSERT INTO conversations (id, workspace, endpoint, upstream, model, created_at, updated_at, activity, handoff_of)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: TouchConversation :exec
UPDATE conversations SET updated_at = ?, activity = ? WHERE id = ?;

-- name: NextRunSeq :one
SELECT CAST(coalesce(max(seq), 0) + 1 AS INTEGER) FROM runs WHERE conversation_id = ?;

-- name: NextMessageSeq :one
SELECT CAST(coalesce(max(seq), 0) + 1 AS INTEGER) FROM messages WHERE conversation_id = ?;

-- name: InsertRun :exec
INSERT INTO runs (id, conversation_id, seq, started_at) VALUES (?, ?, ?, ?);

-- name: InsertRunModelTarget :exec
INSERT INTO run_model_targets (run_id, upstream, model, effort, requested_upstream, requested_model, requested_effort, expected_run_id, context_window)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: RunRequestModelChoice :one
SELECT c.endpoint, CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, CAST(coalesce(t.effort, '') AS TEXT) AS effort,
       t.requested_upstream, t.requested_model, t.requested_effort, t.expected_run_id
FROM runs r JOIN conversations c ON c.id = r.conversation_id
LEFT JOIN run_model_targets t ON t.run_id = r.id
WHERE r.id = ?;

-- name: FinishRun :execrows
UPDATE runs SET outcome = ?, finished_at = ? WHERE id = ? AND outcome IS NULL;

-- name: InsertRunFailure :exec
INSERT INTO run_failures (run_id, message) VALUES (?, ?);

-- name: RunLastActivity :one
SELECT CAST(max(r.started_at, coalesce(r.finished_at, 0),
       coalesce((SELECT max(max(q.started_at, coalesce(q.finished_at, 0))) FROM model_requests q WHERE q.run_id = r.id), 0),
       coalesce((SELECT max(max(o.started_at, coalesce(o.settled_at, 0))) FROM operations o WHERE o.run_id = r.id), 0)) AS INTEGER) AS at
FROM runs r WHERE r.id = ?;

-- name: CurrentOperation :many
SELECT tool, action, started_at FROM operations
WHERE run_id = ? AND settled_at IS NULL AND decision = 'allowed'
ORDER BY seq DESC LIMIT 1;

-- name: CurrentRequest :many
SELECT started_at FROM model_requests
WHERE run_id = ? AND finished_at IS NULL
ORDER BY seq DESC LIMIT 1;

-- name: InsertMessage :exec
INSERT INTO messages (conversation_id, seq, run_id, role, content, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: SaveCommentary :exec
UPDATE messages SET commentary_ends = ? WHERE run_id = ? AND role = 'assistant';

-- name: ListTurns :many
SELECT r.id, r.outcome, u.content AS prompt, a.content AS answer,
       w.run_id AS work_run_id, w.format, w.retain_context, rec.disposition, snap.content AS snapshot,
       EXISTS(SELECT 1 FROM queued_messages qm WHERE qm.run_id = r.id AND qm.notification = 1) AS notification
FROM runs r
JOIN messages u ON u.run_id = r.id AND u.role = 'user'
LEFT JOIN messages a ON a.run_id = r.id AND a.role = 'assistant'
LEFT JOIN work_runs w ON w.run_id = r.id
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN context_snapshots snap ON snap.run_id = r.id
WHERE r.conversation_id = ?
ORDER BY r.seq;

-- name: TranscriptTurns :many
SELECT EXISTS(SELECT 1 FROM project_agent_chats c WHERE c.work_id = ar.work_id) AS project_chat,
       EXISTS(SELECT 1 FROM project_session_replies sr WHERE sr.run_id = r.id) AS project_session_reply,
       CAST(coalesce(ar.work_id, '') AS TEXT) AS project_work_id,
       r.id, r.outcome, r.started_at, r.finished_at, u.content AS prompt, a.content AS answer, a.commentary_ends,
       CAST(COALESCE(CASE WHEN a.commentary_ends IS NULL AND r.outcome = 'completed' THEN
         (SELECT length(CAST(cr.text AS BLOB)) FROM context_replies cr
          WHERE cr.aborted = 0 AND cr.request_id =
            (SELECT id FROM model_requests WHERE run_id = r.id ORDER BY number DESC LIMIT 1)
            AND cr.text <> '' AND substr(a.content, -length(cr.text)) = cr.text)
       END, 0) AS INTEGER) AS legacy_final_bytes,
       CAST((SELECT json_group_array(DISTINCT tool) FROM operations WHERE run_id = r.id) AS TEXT) AS activity,
       w.format, rec.disposition, CAST(coalesce(rf.message, '') AS TEXT) AS failure,
       EXISTS(SELECT 1 FROM queued_messages qm WHERE qm.run_id = r.id AND qm.notification = 1) AS notification
FROM runs r
JOIN messages u ON u.run_id = r.id AND u.role = 'user'
LEFT JOIN messages a ON a.run_id = r.id AND a.role = 'assistant'
LEFT JOIN work_runs w ON w.run_id = r.id
LEFT JOIN project_agent_runs ar ON ar.request_id = w.client_request_id
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN run_failures rf ON rf.run_id = r.id
WHERE r.conversation_id = ?
ORDER BY r.seq;

-- name: ConversationActivity :many
-- An unknown effect is never a failure. A cancelled operation without an
-- effect never ran, so it did not succeed either.
SELECT o.run_id, o.tool, o.action, count(*) AS operations,
       CAST(sum(o.effect IS NOT NULL AND o.effect <> 'unknown'
                AND (o.outcome <> 'ok' OR coalesce(o.exit_code, 0) <> 0)) AS INTEGER) AS failed,
       CAST(sum(o.effect IS NULL OR o.effect = 'unknown') AS INTEGER) AS unknown
FROM operations o JOIN runs r ON r.id = o.run_id
WHERE r.conversation_id = ?
GROUP BY o.run_id, o.tool, o.action
ORDER BY o.run_id, min(o.seq);

-- name: LatestRun :many
SELECT id FROM runs WHERE conversation_id = ? ORDER BY seq DESC LIMIT 1;

-- name: ClientRequest :many
SELECT r.id, r.conversation_id, r.seq, r.outcome, c.workspace, u.content AS prompt, rec.disposition, w.side_of_run_id,
       w.side_kind, so.conversation_id AS side_of_conversation, c.handoff_of, w.follows_run_id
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

-- name: SetOperationParent :exec
UPDATE operations SET parent_id = ? WHERE id = ? AND run_id = ?;

-- name: SetOperationAction :exec
UPDATE operations SET action = ? WHERE id = ? AND run_id = ?;

-- name: OpenCodeOperation :one
SELECT count(*) FROM operations
WHERE id = ? AND run_id = ? AND request_id = ? AND tool = 'code' AND decision = 'allowed'
  AND parent_id IS NULL AND settled_at IS NULL;

-- name: OperationParent :one
SELECT parent_id FROM operations WHERE id = ? AND run_id = ?;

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
WHERE r.conversation_id = ? AND (o.effect IS NULL OR o.effect = 'unknown') AND o.parent_id IS NULL
ORDER BY r.seq, o.seq;

-- name: FindRun :many
SELECT id FROM runs WHERE id >= sqlc.arg(low) AND id < sqlc.arg(high) ORDER BY id LIMIT 2;

-- name: GetRunRecord :one
SELECT r.id, r.conversation_id, r.started_at, r.finished_at, r.outcome,
       c.workspace, c.endpoint, CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, CAST(coalesce(t.effort, '') AS TEXT) AS effort, c.handoff_of,
       w.agent_id, w.instance_id, w.computer, w.initiator, w.instruction_seq, w.provider, w.state,
       w.format, w.retain_context, w.client_request_id, w.follows_run_id, w.cancel_accepted_at, w.side_of_run_id, w.side_kind
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
LEFT JOIN run_model_targets t ON t.run_id = r.id
WHERE r.id = ?;

-- name: GetGrant :one
SELECT * FROM grants WHERE run_id = ?;

-- name: LatestRequestUsage :many
SELECT m.input_tokens, m.cache_read_tokens, m.cache_write_tokens FROM model_requests m
JOIN runs r ON r.id = m.run_id
WHERE r.conversation_id = ? AND m.upstream = 'reported'
ORDER BY m.started_at DESC LIMIT 1;

-- name: ListRequests :many
SELECT * FROM model_requests WHERE run_id = ? ORDER BY seq;

-- name: ListOperations :many
SELECT * FROM operations WHERE run_id = ? ORDER BY seq;

-- name: ListOperationsPage :many
SELECT sqlc.embed(o), CAST(coalesce(wc.path, '') AS TEXT) AS changed_path
FROM operations o LEFT JOIN workspace_changes wc ON wc.operation_id = o.id
WHERE o.run_id = sqlc.arg(run_id) AND o.seq > sqlc.arg(after)
ORDER BY o.seq LIMIT sqlc.arg(page_size);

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

-- name: SaveAssistantFinalReply :exec
-- Keep just the terminal text of non-retained assistant work; no call payloads.
-- A retained reply already has a row for this request.
INSERT INTO context_replies (request_id, run_id, text, aborted, calls)
SELECT mr.id, mr.run_id, sqlc.arg(reply_text), 0, '[]'
FROM model_requests mr
WHERE mr.run_id = sqlc.arg(run_id)
  AND EXISTS (SELECT 1 FROM assistant_work w WHERE w.run_id = sqlc.arg(run_id))
ORDER BY number DESC LIMIT 1
ON CONFLICT(request_id) DO NOTHING;

-- name: ListContextReplies :many
SELECT * FROM context_replies WHERE run_id = ?;

-- name: InsertContextResult :exec
INSERT INTO context_results (operation_id, run_id, content, is_error) VALUES (?, ?, ?, ?);

-- name: ListContextResults :many
SELECT * FROM context_results WHERE run_id = ?;

-- name: InsertContextMask :execrows
INSERT INTO context_masks (operation_id, run_id, request_id, masking_run_id, bytes, masked_at)
SELECT o.id, o.run_id, sqlc.arg(request_id), sqlc.arg(masking_run_id), sqlc.arg(bytes), sqlc.arg(masked_at)
FROM operations o JOIN runs r ON r.id = o.run_id
WHERE o.id = sqlc.arg(operation_id) AND r.conversation_id = sqlc.arg(conversation_id) AND o.settled_at IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM context_masks m WHERE m.operation_id = o.id);

-- name: ListContextMasks :many
SELECT * FROM context_masks WHERE run_id = ?;

-- name: GetWorkRun :one
SELECT r.conversation_id, r.outcome, w.format, w.retain_context, w.cancel_accepted_at
FROM runs r JOIN work_runs w ON w.run_id = r.id
WHERE r.id = ?;

-- name: SideTarget :one
SELECT r.conversation_id, r.outcome, c.workspace, c.endpoint, CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, w.agent_id, w.closing_at,
       EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id) AS decided
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
LEFT JOIN run_model_targets t ON t.run_id = r.id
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
INSERT INTO steering (id, run_id, seq, content, client_request_id, accepted_at, notification) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetSteering :one
SELECT s.id, s.run_id, s.seq, s.delivered_request_id, r.conversation_id, r.outcome,
       EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = s.run_id) AS decided
FROM steering s JOIN runs r ON r.id = s.run_id
WHERE s.id = ?;

-- name: PendingSteering :many
SELECT id, seq, content, notification FROM steering WHERE run_id = ? AND delivered_request_id IS NULL ORDER BY seq;

-- name: DeliverSteering :execrows
UPDATE steering SET delivered_request_id = sqlc.arg(request_id), delivered_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND run_id = sqlc.arg(run_id) AND delivered_request_id IS NULL;

-- name: CloseAcceptance :exec
UPDATE work_runs SET closing_at = coalesce(closing_at, sqlc.arg(now)) WHERE run_id = sqlc.arg(run_id);

-- name: RunSteering :many
SELECT id, seq, delivered_request_id, notification FROM steering WHERE run_id = ? ORDER BY seq;

-- name: ConversationSteering :many
SELECT s.id, s.run_id, s.seq, s.content, s.delivered_request_id, s.notification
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

-- name: AdmissionParent :one
SELECT r.conversation_id, r.outcome, w.closing_at, w.cancel_accepted_at,
       EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id) AS decided,
       g.id AS grant_id,
       c.workspace, c.endpoint, CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, CAST(coalesce(t.effort, '') AS TEXT) AS effort
FROM runs r
JOIN work_runs w ON w.run_id = r.id
JOIN grants g ON g.run_id = r.id
JOIN conversations c ON c.id = r.conversation_id
LEFT JOIN run_model_targets t ON t.run_id = r.id
WHERE r.id = ?;

-- name: GetDelegation :many
SELECT * FROM delegations WHERE child_run_id = ?;

-- name: DelegationByKey :many
SELECT d.child_run_id, d.depth, d.allow_delegation, d.brief_sha256, r.conversation_id,
       CAST(coalesce(t.upstream, c.upstream) AS TEXT) AS upstream,
       CAST(coalesce(t.model, c.model) AS TEXT) AS model, CAST(coalesce(t.effort, '') AS TEXT) AS effort
FROM delegations d
JOIN runs r ON r.id = d.child_run_id
JOIN conversations c ON c.id = r.conversation_id
LEFT JOIN run_model_targets t ON t.run_id = r.id
WHERE d.parent_run_id = ? AND d.request_id = ? AND d.call_id = ?;

-- name: DelegateOperation :one
SELECT count(*) FROM operations
WHERE id = ? AND run_id = ? AND request_id = ? AND call_id = ? AND settled_at IS NULL AND decision = 'allowed';

-- name: CancelledAncestors :one
WITH RECURSIVE up (run_id) AS (
    SELECT d.parent_run_id FROM delegations d WHERE d.child_run_id = sqlc.arg(run_id)
    UNION
    SELECT d.parent_run_id FROM delegations d JOIN up ON d.child_run_id = up.run_id
)
SELECT count(*) FROM work_runs w JOIN up ON w.run_id = up.run_id WHERE w.cancel_accepted_at IS NOT NULL;

-- name: TreeCounts :one
SELECT
    (SELECT count(*) FROM delegations d WHERE d.root_run_id = sqlc.arg(root)) AS children,
    (SELECT count(*) FROM delegations d JOIN runs r ON r.id = d.child_run_id
     WHERE d.root_run_id = sqlc.arg(root) AND r.outcome IS NULL
       AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = d.child_run_id)) AS active,
    (SELECT count(*) FROM runs r
     WHERE r.id = sqlc.arg(root) AND r.outcome IS NULL
       AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id)) AS root_live,
    (SELECT count(*) FROM model_requests m
     WHERE m.run_id = sqlc.arg(root) OR m.run_id IN (SELECT d.child_run_id FROM delegations d WHERE d.root_run_id = sqlc.arg(root))) AS requests,
    (SELECT CAST(coalesce(sum(m.input_tokens), 0) AS INTEGER) FROM model_requests m
     WHERE m.run_id = sqlc.arg(root) OR m.run_id IN (SELECT d.child_run_id FROM delegations d WHERE d.root_run_id = sqlc.arg(root))) AS input_tokens,
    (SELECT CAST(coalesce(sum(m.output_tokens), 0) AS INTEGER) FROM model_requests m
     WHERE m.run_id = sqlc.arg(root) OR m.run_id IN (SELECT d.child_run_id FROM delegations d WHERE d.root_run_id = sqlc.arg(root))) AS output_tokens;

-- name: DeliveredSteeringCount :one
SELECT count(*) FROM steering WHERE run_id = ? AND delivered_request_id IS NOT NULL AND notification = 0;

-- name: InsertDelegation :exec
INSERT INTO delegations (child_run_id, parent_run_id, root_run_id, depth, allow_delegation, request_id, call_id, operation_id,
                         parent_grant_id, brief_sha256, objective_rev, accepted_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertNotice :exec
INSERT INTO delegation_notices (child_run_id, parent_run_id, outcome, summary, recorded_at)
SELECT d.child_run_id, d.parent_run_id, CAST(sqlc.arg(outcome) AS TEXT), CAST(sqlc.arg(summary) AS TEXT), CAST(sqlc.arg(now) AS INTEGER)
FROM delegations d WHERE d.child_run_id = sqlc.arg(child_run_id)
ON CONFLICT (child_run_id) DO NOTHING;

-- name: PendingNotices :many
SELECT n.child_run_id, d.call_id, n.outcome, n.summary, d.objective_rev
FROM delegation_notices n
JOIN delegations d ON d.child_run_id = n.child_run_id
JOIN runs pr ON pr.id = n.parent_run_id
WHERE n.parent_run_id = ? AND n.delivered_request_id IS NULL AND pr.outcome IS NULL
  AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = n.parent_run_id)
ORDER BY n.recorded_at, n.child_run_id;

-- name: DeliverNotice :execrows
UPDATE delegation_notices
SET delivered_request_id = sqlc.arg(request_id), delivered_at = sqlc.arg(now), superseded = sqlc.arg(superseded)
WHERE child_run_id = sqlc.arg(child_run_id) AND parent_run_id = sqlc.arg(parent_run_id) AND delivered_request_id IS NULL;

-- name: DeliveredNotice :many
SELECT n.child_run_id, d.call_id, n.outcome, n.summary, n.superseded
FROM delegation_notices n JOIN delegations d ON d.child_run_id = n.child_run_id
WHERE n.child_run_id = ? AND n.parent_run_id = ? AND n.delivered_request_id IS NOT NULL;

-- name: ConversationNotices :many
SELECT n.child_run_id, n.parent_run_id, d.call_id, d.objective_rev, n.outcome, n.summary,
       n.delivered_request_id, n.superseded
FROM delegation_notices n
JOIN delegations d ON d.child_run_id = n.child_run_id
JOIN runs pr ON pr.id = n.parent_run_id
WHERE pr.conversation_id = ?
ORDER BY pr.seq, n.recorded_at, n.child_run_id;

-- name: UnsettledChildren :one
SELECT count(*) FROM delegations d JOIN runs r ON r.id = d.child_run_id
WHERE d.parent_run_id = ? AND r.outcome IS NULL
  AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = d.child_run_id);

-- name: UnsettledDescendants :many
WITH RECURSIVE down (run_id) AS (
    SELECT d.child_run_id FROM delegations d WHERE d.parent_run_id = sqlc.arg(run_id)
    UNION
    SELECT d.child_run_id FROM delegations d JOIN down ON d.parent_run_id = down.run_id
)
SELECT r.id FROM runs r JOIN down ON down.run_id = r.id
WHERE r.outcome IS NULL AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id)
ORDER BY r.id;

-- name: ChildLinks :many
SELECT d.child_run_id, d.depth, d.allow_delegation, d.request_id, d.call_id, d.objective_rev, g.mode, g.granter,
       r.outcome, rec.disposition, n.recorded_at AS notice_at, n.delivered_request_id, n.superseded
FROM delegations d
JOIN grants g ON g.run_id = d.child_run_id
JOIN runs r ON r.id = d.child_run_id
LEFT JOIN recoveries rec ON rec.run_id = d.child_run_id
LEFT JOIN delegation_notices n ON n.child_run_id = d.child_run_id
WHERE d.parent_run_id = ?
ORDER BY d.accepted_at, d.child_run_id;

-- name: InsertJob :exec
INSERT INTO jobs (id, workspace, instance_id, computer, initiator, grant_mode, granter, grant_via, command_sha256, timeout_ns, state, accepted_at, run_id)
VALUES (?, ?, ?, 'local', 'user', 'allow_native', 'runtime', 'trusted_default', ?, ?, 'accepted', ?, ?);

-- name: InsertJobReceipt :exec
INSERT INTO job_receipts (workspace, request_id, fingerprint, job_id) VALUES (?, ?, ?, ?);

-- name: GetJobReceipt :one
SELECT fingerprint, job_id FROM job_receipts WHERE workspace = ? AND request_id = ?;

-- name: StartJob :execrows
UPDATE jobs SET state = 'running', pid = ?, started_at = ? WHERE id = ? AND state = 'accepted';

-- name: SettleJob :execrows
UPDATE jobs SET state = ?, exit_code = ?, output_bytes = ?, output_incomplete = ?, ended_at = ?
WHERE id = ? AND state IN ('accepted', 'running');

-- name: RequestJobStop :execrows
UPDATE jobs SET stop_requested_at = ?
WHERE id = ? AND state IN ('accepted', 'running') AND stop_requested_at IS NULL;

-- name: GetJob :one
SELECT * FROM jobs WHERE id = ?;

-- name: FindJob :many
SELECT id FROM jobs
WHERE workspace = sqlc.arg(workspace) AND id >= sqlc.arg(low) AND id < sqlc.arg(high)
ORDER BY id
LIMIT 2;

-- name: ListJobs :many
SELECT * FROM jobs WHERE workspace = sqlc.arg(workspace) ORDER BY accepted_at DESC, id LIMIT sqlc.arg(row_limit);

-- name: InsertAssistant :exec
INSERT INTO assistants (id, name, created_at, files_ready) VALUES (?, ?, ?, 1);

-- name: GetAssistant :many
SELECT * FROM assistants WHERE id = ?;

-- name: AssistantByName :many
SELECT * FROM assistants WHERE name = ?;

-- name: ListAssistants :many
SELECT * FROM assistants WHERE archived_at IS NULL ORDER BY name;

-- name: ArchiveAssistant :exec
UPDATE assistants SET archived_at = ? WHERE id = ?;

-- name: GetAssistantProfile :one
SELECT a.name, a.archived_at, a.files_ready, p.instructions, p.skills
FROM assistants a LEFT JOIN assistant_profiles p ON p.assistant_id = a.id
WHERE a.id = ?;

-- name: UpsertAssistantProfile :exec
INSERT INTO assistant_profiles (assistant_id, instructions, skills) VALUES (?, '', ?)
ON CONFLICT (assistant_id) DO UPDATE SET skills = excluded.skills;

-- name: AssistantOpenResponsibility :many
SELECT id, workspace FROM assistant_responsibilities
WHERE assistant_id = ? AND ended_at IS NULL ORDER BY created_at, id LIMIT 1;

-- name: AssistantActiveProject :many
SELECT p.name FROM project_agents pa JOIN projects p ON p.id = pa.project_id
WHERE pa.assistant_id = ? AND pa.removed_at IS NULL ORDER BY p.name LIMIT 1;

-- name: AssistantUnsettledRuns :many
WITH attributed(run_id) AS (
    SELECT aw.run_id FROM assistant_work aw WHERE aw.assistant_id = sqlc.arg(assistant_id)
    UNION
    SELECT COALESCE(receipt.run_id, accepted.run_id)
    FROM project_work w
    JOIN project_agent_runs receipt ON receipt.work_id = w.id
    LEFT JOIN work_runs accepted ON accepted.client_request_id = receipt.request_id
    WHERE w.assistant_id = sqlc.arg(assistant_id)
    UNION
    SELECT reply.run_id FROM project_session_replies reply
    JOIN runs r ON r.id = reply.run_id
    JOIN project_work w ON w.conversation_id = r.conversation_id
    JOIN project_agent_chats chat ON chat.work_id = w.id
    WHERE w.assistant_id = sqlc.arg(assistant_id)
    UNION
    SELECT r.id FROM assistant_chats chat JOIN runs r ON r.conversation_id = chat.conversation_id
    WHERE chat.assistant_id = sqlc.arg(assistant_id)
)
SELECT r.id, r.conversation_id FROM attributed a
JOIN runs r ON r.id = a.run_id
LEFT JOIN recoveries rec ON rec.run_id = r.id
WHERE r.outcome IS NULL AND rec.run_id IS NULL ORDER BY r.started_at, r.id;

-- name: InsertResponsibility :exec
INSERT INTO assistant_responsibilities (id, assistant_id, workspace, objective, created_at) VALUES (?, ?, ?, ?, ?);

-- name: InsertRepeat :exec
INSERT INTO assistant_repeats (responsibility_id, generation, every_ns, timeout_ns, next_at)
VALUES (?, ?, ?, ?, ?);

-- name: GetRepeat :many
SELECT * FROM assistant_repeats WHERE responsibility_id = ?;

-- name: AdvanceRepeat :execrows
UPDATE assistant_repeats SET next_at = sqlc.arg(advanced_at), last_trigger_id = sqlc.arg(last_trigger_id), last_status = sqlc.arg(last_status)
WHERE responsibility_id = sqlc.arg(responsibility_id) AND generation = sqlc.arg(generation) AND next_at = sqlc.arg(expected_at);

-- name: SettleRepeat :exec
UPDATE assistant_repeats SET last_status = ? WHERE responsibility_id = ? AND last_trigger_id = ?;

-- name: InsertRepeatWork :exec
INSERT INTO assistant_work (id, assistant_id, responsibility_id, request_id, triggered_at, recurring)
SELECT sqlc.arg(trigger_id), r.assistant_id, r.id, sqlc.arg(request_id), sqlc.arg(triggered_at), 1
FROM assistant_responsibilities r WHERE r.id = sqlc.arg(responsibility_id);

-- name: DeleteRepeat :exec
DELETE FROM assistant_repeats WHERE responsibility_id = ?;

-- name: ListRepeats :many
SELECT s.responsibility_id, s.generation, s.every_ns, s.timeout_ns, s.next_at, s.last_trigger_id,
    CAST(COALESCE(run.outcome, rec.disposition, CASE WHEN work.run_id IS NOT NULL THEN 'started' END, s.last_status) AS TEXT) AS last_status
FROM assistant_repeats s
JOIN assistant_responsibilities r ON r.id = s.responsibility_id
LEFT JOIN assistant_work work ON work.id = s.last_trigger_id
LEFT JOIN runs run ON run.id = work.run_id
LEFT JOIN recoveries rec ON rec.run_id = run.id
WHERE r.workspace = sqlc.arg(workspace) AND r.ended_at IS NULL
  AND (sqlc.arg(responsibility_id) = '' OR s.responsibility_id = sqlc.arg(responsibility_id))
ORDER BY s.next_at, s.responsibility_id;

-- name: GetResponsibility :many
SELECT * FROM assistant_responsibilities WHERE id = ?;

-- name: EndResponsibility :execrows
UPDATE assistant_responsibilities SET ended_at = ? WHERE id = ? AND ended_at IS NULL;

-- name: AssistantResponsibilities :many
SELECT * FROM assistant_responsibilities WHERE assistant_id = ? ORDER BY created_at, id;

-- name: LegacyAssistants :many
SELECT * FROM assistants WHERE files_ready = 0 ORDER BY created_at, id;

-- name: MarkAssistantFilesReady :exec
UPDATE assistants SET files_ready = 1 WHERE id = ?;

-- name: ClearLegacyInstructions :exec
UPDATE assistant_profiles SET instructions = '' WHERE assistant_id = ?;

-- name: ClearLegacyMemory :exec
UPDATE assistant_memory SET text = NULL WHERE assistant_id = ?;

-- name: GetMemoryRoot :many
SELECT path, identity FROM memory_root WHERE singleton = 1;

-- name: AssistantMemory :many
SELECT * FROM assistant_memory WHERE assistant_id = ? ORDER BY created_at, id;

-- name: InsertAssistantWork :exec
INSERT INTO assistant_work (id, assistant_id, responsibility_id, request_id, triggered_at) VALUES (?, ?, ?, ?, ?);

-- name: GetAssistantWork :many
SELECT * FROM assistant_work WHERE id = ?;

-- name: EventRuleRemoved :one
SELECT EXISTS (
    SELECT 1 FROM assistant_event_deliveries d
    WHERE d.trigger_id = ? AND NOT EXISTS (SELECT 1 FROM assistant_event_rules r WHERE r.id = d.rule_id)
);

-- name: LinkAssistantWork :exec
UPDATE assistant_work SET run_id = ?, conversation_id = ? WHERE id = ? AND run_id IS NULL;

-- name: AssistantWorkList :many
SELECT * FROM assistant_work WHERE assistant_id = ? ORDER BY triggered_at, id;

-- name: AssistantWorkByRequest :many
SELECT * FROM assistant_work WHERE request_id = ?;

-- name: AssistantConversationCandidates :many
SELECT c.id AS conversation_id, r.id AS first_run_id, r.started_at
FROM assistant_work w
JOIN runs r ON r.id = w.run_id AND r.seq = 1
JOIN conversations c ON c.id = r.conversation_id AND c.id = w.conversation_id
WHERE w.responsibility_id = ? AND w.assistant_id = ? AND c.workspace = ?
ORDER BY r.started_at DESC LIMIT 2;

-- name: FindAssistantWork :many
WITH candidates AS (
    SELECT a.id AS assistant_id, a.name AS assistant_name, resp.id AS responsibility_id,
           w.id AS work_id, r.id AS run_id, r.conversation_id, r.started_at,
           CAST(coalesce(r.outcome, rec.disposition) AS TEXT) AS outcome,
           instr(lower(resp.objective), lower(sqlc.arg(query))) > 0 AS objective_matched,
           instr(lower(coalesce(answer.content, '')), lower(sqlc.arg(query))) > 0 AS answer_matched
    FROM assistant_work w
    JOIN assistants a ON a.id = w.assistant_id
    JOIN assistant_responsibilities resp ON resp.id = w.responsibility_id AND resp.assistant_id = a.id
    JOIN runs r ON r.id = w.run_id AND r.conversation_id = w.conversation_id
    JOIN conversations c ON c.id = r.conversation_id
    LEFT JOIN messages answer ON answer.run_id = r.id AND answer.conversation_id = c.id AND answer.role = 'assistant'
    LEFT JOIN recoveries rec ON rec.run_id = r.id
    WHERE c.workspace = sqlc.arg(workspace) AND resp.workspace = sqlc.arg(workspace)
      AND (sqlc.arg(assistant_name) = '' OR a.name = sqlc.arg(assistant_name))
      AND (r.outcome IS NOT NULL OR rec.disposition IS NOT NULL)
)
SELECT * FROM candidates WHERE objective_matched OR answer_matched
ORDER BY started_at DESC, run_id DESC LIMIT sqlc.arg(result_limit);

-- name: AssistantFinalAnswer :many
SELECT c.id AS conversation_id,
       CAST(CASE WHEN r.outcome = 'completed'
                  AND length(CAST(answer.text AS BLOB)) <= CAST(sqlc.arg(max_bytes) AS INTEGER)
                 THEN answer.text ELSE '' END AS TEXT) AS final_answer
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN assistant_work w ON w.run_id = r.id AND w.conversation_id = c.id
JOIN assistant_responsibilities resp ON resp.id = w.responsibility_id AND resp.assistant_id = w.assistant_id
LEFT JOIN context_replies answer ON answer.run_id = r.id AND answer.aborted = 0
    AND answer.request_id = (SELECT id FROM model_requests WHERE run_id = r.id ORDER BY number DESC LIMIT 1)
WHERE r.id = sqlc.arg(run_id) AND c.workspace = sqlc.arg(workspace) AND resp.workspace = sqlc.arg(workspace)
LIMIT 2;

-- name: WorkspaceAssistantWorkIDs :many
SELECT w.id
FROM assistant_responsibilities a JOIN assistant_work w ON w.responsibility_id = a.id
WHERE a.workspace = ?;

-- name: WorkspaceAssistantResults :many
SELECT w.id AS trigger_id, w.assistant_id, w.responsibility_id, r.id AS run_id,
       r.conversation_id, r.outcome, rec.disposition
FROM assistant_responsibilities a
JOIN assistant_work w ON w.responsibility_id = a.id
JOIN runs r ON r.id = w.run_id
LEFT JOIN recoveries rec ON rec.run_id = r.id
WHERE a.workspace = ? AND (r.outcome IS NOT NULL OR rec.disposition IS NOT NULL)
ORDER BY w.triggered_at, w.id;

-- name: RunOutcome :many
SELECT r.conversation_id, r.outcome, rec.disposition
FROM runs r LEFT JOIN recoveries rec ON rec.run_id = r.id
WHERE r.id = ?;

-- name: WorkspaceTimeline :many
SELECT r.id, r.conversation_id, r.started_at, r.finished_at, r.outcome, rec.disposition,
       w.format, w.side_kind, g.mode, d.parent_run_id,
       (SELECT count(*) FROM workspace_changes wc WHERE wc.run_id = r.id) AS change_count,
       (SELECT count(*) FROM operations o WHERE o.run_id = r.id AND (o.effect IS NULL OR o.effect = 'unknown')) AS unknown_count
FROM runs r
JOIN conversations c ON c.id = r.conversation_id
JOIN work_runs w ON w.run_id = r.id
JOIN grants g ON g.run_id = r.id
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN delegations d ON d.child_run_id = r.id
WHERE c.workspace = ?
ORDER BY r.started_at DESC, r.id DESC
LIMIT ?;

-- name: RunChangedPaths :many
SELECT DISTINCT path FROM workspace_changes WHERE run_id = ? ORDER BY path LIMIT ?;

-- name: InsertProject :exec
INSERT INTO projects (id, name, created_at) VALUES (?, ?, ?);

-- name: GetProject :many
SELECT * FROM projects WHERE id = ?;

-- name: ProjectByName :many
SELECT * FROM projects WHERE name = ?;

-- name: ListProjects :many
SELECT * FROM projects ORDER BY name;

-- name: InsertProjectWorkspace :exec
INSERT INTO project_workspaces (workspace, project_id, attached_at) VALUES (?, ?, ?);

-- name: WorkspaceProject :many
SELECT * FROM project_workspaces WHERE workspace = ?;

-- name: ProjectWorkspaces :many
SELECT * FROM project_workspaces WHERE project_id = ? ORDER BY attached_at, workspace;

-- name: InsertProjectAgent :exec
INSERT INTO project_agents (id, project_id, assistant_id, added_at) VALUES (?, ?, ?, ?);

-- name: ActiveProjectAgent :many
SELECT * FROM project_agents WHERE project_id = ? AND assistant_id = ? AND removed_at IS NULL;

-- name: RemoveProjectAgent :execrows
UPDATE project_agents SET removed_at = ? WHERE id = ? AND removed_at IS NULL;

-- name: ProjectAgents :many
SELECT pa.id, pa.project_id, pa.assistant_id, pa.added_at, pa.removed_at, a.name, a.created_at AS assistant_created_at
FROM project_agents pa JOIN assistants a ON a.id = pa.assistant_id
WHERE pa.project_id = ?
ORDER BY pa.added_at, pa.id;

-- name: InsertProjectWork :exec
INSERT INTO project_work (id, project_id, assistant_id, kind, workspace, conversation_id, from_run_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetProjectWork :many
SELECT * FROM project_work WHERE id = ?;

-- name: LinkProjectWork :exec
UPDATE project_work SET conversation_id = ? WHERE id = ? AND conversation_id IS NULL;

-- name: ProjectWorkList :many
SELECT * FROM project_work WHERE project_id = ? ORDER BY created_at, id;

-- name: ConversationHolder :many
SELECT * FROM project_work WHERE conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: InsertProjectAgentRun :exec
INSERT INTO project_agent_runs (request_id, work_id, recorded_at) VALUES (?, ?, ?);

-- name: GetProjectAgentRun :many
SELECT * FROM project_agent_runs WHERE request_id = ?;

-- name: DeleteUnlinkedProjectAgentRun :exec
DELETE FROM project_agent_runs WHERE request_id = ? AND run_id IS NULL;

-- name: LinkProjectAgentRun :exec
UPDATE project_agent_runs SET run_id = ? WHERE request_id = ? AND run_id IS NULL;

-- name: ProjectAgentRuns :many
SELECT * FROM project_agent_runs WHERE work_id = ? ORDER BY recorded_at, request_id;

-- name: ConversationRunRequests :many
SELECT r.id, w.client_request_id
FROM runs r LEFT JOIN work_runs w ON w.run_id = r.id
WHERE r.conversation_id = ?
ORDER BY r.seq;

-- name: InsertAutomation :one
INSERT INTO automation_runs (id, client_request_id, workspace, instance_id, computer, os_user, fingerprint,
                             trigger_at, deadline, timeout_ns, state, started_at)
VALUES (sqlc.arg(id), sqlc.arg(client_request_id), sqlc.arg(workspace), sqlc.arg(instance_id), sqlc.arg(computer),
        sqlc.arg(os_user), sqlc.arg(fingerprint), sqlc.arg(trigger_at), sqlc.arg(deadline), sqlc.arg(timeout_ns),
        'waiting', sqlc.arg(now))
RETURNING *;

-- name: AutomationByRequest :many
SELECT * FROM automation_runs WHERE client_request_id = ?;

-- name: AutomationRequestUsed :one
SELECT count(*) FROM automation_runs WHERE client_request_id = ?;

-- name: FindAutomationRun :many
SELECT * FROM automation_runs WHERE id >= sqlc.arg(low) AND id < sqlc.arg(high) ORDER BY id LIMIT 2;

-- name: AutomationIntent :execrows
UPDATE automation_runs SET intent_at = sqlc.arg(now), state = 'launching'
WHERE id = sqlc.arg(id) AND intent_at IS NULL AND stopping_at IS NULL
  AND outcome IS NULL AND recovery_disposition IS NULL AND fingerprint = sqlc.arg(fingerprint);

-- name: AutomationStopping :execrows
UPDATE automation_runs SET stopping_at = coalesce(stopping_at, sqlc.arg(now)), state = 'stopping'
WHERE id = sqlc.arg(id) AND outcome IS NULL AND recovery_disposition IS NULL;

-- name: SettleAutomation :execrows
UPDATE automation_runs
SET disposition = sqlc.arg(disposition), reason = sqlc.arg(reason), launched = sqlc.arg(launched),
    exit_code = sqlc.arg(exit_code), outcome = sqlc.arg(outcome), state = sqlc.arg(outcome),
    finished_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND outcome IS NULL AND recovery_disposition IS NULL;

-- name: UndecidedAutomations :many
SELECT id FROM automation_runs
WHERE outcome IS NULL AND recovery_disposition IS NULL
ORDER BY started_at, id;

-- name: RecoverAutomation :many
UPDATE automation_runs
SET recovery_disposition = CASE WHEN stopping_at IS NULL THEN 'interrupted' ELSE 'stopped' END,
    recovery_launch = CASE WHEN intent_at IS NULL THEN 'not_started' ELSE 'unknown' END,
    recovery_decided_at = sqlc.arg(now), recovery_instance_id = sqlc.arg(instance_id)
WHERE id = sqlc.arg(id) AND outcome IS NULL AND recovery_disposition IS NULL
RETURNING *;

-- name: ListProjectAgentChats :many
SELECT p.id AS project_id, p.name AS project_name, a.id, a.name,
       ws.workspace, w.conversation_id
FROM project_agents pa
JOIN projects p ON p.id = pa.project_id
JOIN assistants a ON a.id = pa.assistant_id
JOIN project_workspaces ws ON ws.workspace = (
    SELECT home.workspace FROM project_workspaces home
    WHERE home.project_id = p.id ORDER BY home.attached_at, home.workspace LIMIT 1
)
LEFT JOIN project_agent_chats c ON c.project_id = p.id AND c.assistant_id = a.id
LEFT JOIN project_work w ON w.id = c.work_id
WHERE pa.removed_at IS NULL
ORDER BY p.name, a.name, a.id;

-- name: ProjectChatHome :one
SELECT workspace FROM project_workspaces WHERE project_id = ? ORDER BY attached_at, workspace LIMIT 1;

-- name: ProjectChatWork :one
SELECT w.* FROM project_agent_chats c JOIN project_work w ON w.id = c.work_id
WHERE c.project_id = ? AND c.assistant_id = ?;

-- name: InsertProjectChat :exec
INSERT INTO project_agent_chats (project_id, assistant_id, work_id) VALUES (?, ?, ?);

-- name: IsProjectChat :one
SELECT EXISTS(SELECT 1 FROM project_agent_chats WHERE work_id = ?);

-- name: ProjectChatSessions :many
-- The runtime's assignment ID and its namespaced request receipt must agree.
-- The receipt also identifies the run if acceptance preceded LinkAgentRun.
SELECT source.id AS source_run_id, session.id AS run_id, session.conversation_id, session.outcome, recovery.disposition
FROM project_work chat_work
JOIN project_agent_chats chat ON chat.work_id = chat_work.id
    AND chat.project_id = chat_work.project_id AND chat.assistant_id = chat_work.assistant_id
JOIN conversations source_conversation ON source_conversation.id = chat_work.conversation_id
    AND source_conversation.workspace = chat_work.workspace
JOIN project_workspaces checkout ON checkout.workspace = chat_work.workspace AND checkout.project_id = chat.project_id
JOIN runs source ON source.conversation_id = source_conversation.id AND source.outcome = 'completed'
JOIN work_runs source_run ON source_run.run_id = source.id
JOIN project_agent_runs source_receipt ON source_receipt.request_id = source_run.client_request_id
    AND source_receipt.work_id = chat.work_id
    AND (source_receipt.run_id IS NULL OR source_receipt.run_id = source.id)
JOIN project_work assignment ON assignment.kind = 'assignment'
    AND ((assignment.id = 'chat-' || source.id AND assignment.workspace = chat_work.workspace)
         OR assignment.id GLOB 'chat-' || source.id || '-w[0-3]')
    AND assignment.project_id = chat.project_id AND assignment.assistant_id = chat.assistant_id
JOIN project_workspaces assignment_checkout ON assignment_checkout.workspace = assignment.workspace
    AND assignment_checkout.project_id = chat.project_id
JOIN project_agent_runs receipt ON receipt.request_id = 'project-assignment:' || assignment.id AND receipt.work_id = assignment.id
JOIN work_runs accepted ON accepted.client_request_id = receipt.request_id
    AND (receipt.run_id IS NULL OR receipt.run_id = accepted.run_id)
JOIN runs session ON session.id = accepted.run_id AND session.seq = 1
    AND session.conversation_id <> source_conversation.id
    AND (assignment.conversation_id IS NULL OR assignment.conversation_id = session.conversation_id)
JOIN conversations session_conversation ON session_conversation.id = session.conversation_id
    AND session_conversation.workspace = assignment.workspace
LEFT JOIN recoveries recovery ON recovery.run_id = session.id
WHERE chat_work.conversation_id = sqlc.arg(conversation) AND chat_work.workspace = sqlc.arg(workspace)
ORDER BY source.seq DESC, assignment.id LIMIT sqlc.arg(max_sessions);

-- name: InsertProjectSessionReply :execrows
INSERT INTO project_session_replies (run_id, session_run_id) VALUES (?, ?)
ON CONFLICT(session_run_id) DO NOTHING;

-- name: ScheduleAssistantContinuation :exec
INSERT INTO assistant_continuations (report_run_id, source_run_id, owner_workspace, next_step, attempt, evidence, questions)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: PendingAssistantContinuations :many
SELECT task.report_run_id, task.source_run_id, task.next_step, task.attempt, task.evidence, task.questions,
       source.conversation_id AS chat_id, link.assistant_id, link.project_id, project.name AS project_name,
       link.workspace, link.work_id, previous.conversation_id, previous.id AS previous_run_id
FROM assistant_continuations task
JOIN project_session_replies report ON report.run_id = task.report_run_id
JOIN runs source ON source.id = task.source_run_id
JOIN assistant_chats chat ON chat.conversation_id = source.conversation_id
JOIN runs previous ON previous.id = report.session_run_id
JOIN project_work work ON work.conversation_id = previous.conversation_id
JOIN assistant_chat_work link ON link.work_id = work.id AND link.assistant_id = chat.assistant_id
JOIN projects project ON project.id = link.project_id
WHERE task.owner_workspace = ? AND task.run_id IS NULL AND task.stopped = 0
AND (sqlc.arg(report) = '' OR task.report_run_id = sqlc.arg(report));

-- name: StartAssistantContinuation :execrows
UPDATE assistant_continuations SET run_id = sqlc.arg(new_run)
WHERE report_run_id = sqlc.arg(report) AND run_id IS NULL AND stopped = 0
AND EXISTS (SELECT 1 FROM project_session_replies r WHERE r.run_id = assistant_continuations.report_run_id
            AND r.session_run_id = sqlc.arg(previous))
AND NOT EXISTS (
    SELECT 1 FROM runs original JOIN runs newer ON newer.conversation_id = original.conversation_id AND newer.seq > original.seq
    WHERE original.id = assistant_continuations.report_run_id
    AND NOT EXISTS (SELECT 1 FROM project_session_replies auto WHERE auto.run_id = newer.id)
);

-- name: StopAssistantContinuation :exec
UPDATE assistant_continuations SET stopped = 1 WHERE report_run_id = ? AND run_id IS NULL;

-- name: ProjectChatRevisionCurrent :one
SELECT EXISTS (
    SELECT 1 FROM runs expected
    JOIN project_work work ON work.conversation_id = expected.conversation_id
    JOIN project_agent_chats chat ON chat.work_id = work.id
    WHERE work.id = sqlc.arg(work_id) AND expected.id = sqlc.arg(expected_run_id)
    AND NOT EXISTS (
        SELECT 1 FROM runs newer
        WHERE newer.conversation_id = expected.conversation_id AND newer.seq > expected.seq
        AND NOT EXISTS (SELECT 1 FROM project_session_replies reply WHERE reply.run_id = newer.id)
    )
);


-- name: ListMCPIntegrations :many
SELECT i.name, i.definition_path, i.definition_sha256, CAST(COALESCE(active.assistant_id, '') AS TEXT) AS assistant_id
FROM mcp_integrations i
LEFT JOIN (
    SELECT ia.server_name, ia.assistant_id FROM mcp_integration_assignments ia
    JOIN assistants a ON ia.assistant_id = a.id WHERE a.archived_at IS NULL
) active ON active.server_name = i.name
ORDER BY i.name, active.assistant_id;

-- name: AssignedMCPIntegrations :many
SELECT i.* FROM mcp_integrations i
JOIN mcp_integration_assignments ia ON ia.server_name = i.name
JOIN assistants a ON ia.assistant_id = a.id
WHERE a.id = ? AND a.archived_at IS NULL
ORDER BY i.name;

-- name: InsertMCPIntegration :execrows
INSERT INTO mcp_integrations (name, definition_path, definition_sha256) VALUES (?, ?, ?)
ON CONFLICT(name) DO NOTHING;

-- name: DeleteMCPIntegration :execrows
DELETE FROM mcp_integrations WHERE name = ?;

-- name: GetMCPIntegration :one
SELECT * FROM mcp_integrations WHERE name = ?;

-- name: AssignMCPIntegration :exec
INSERT INTO mcp_integration_assignments (server_name, assistant_id) VALUES (?, ?)
ON CONFLICT(server_name, assistant_id) DO NOTHING;

-- name: UnassignMCPIntegration :exec
DELETE FROM mcp_integration_assignments WHERE server_name = ? AND assistant_id = ?;

-- name: GetAssistantChat :one
SELECT c.id, c.workspace FROM assistant_chats chat
JOIN conversations c ON c.id = chat.conversation_id WHERE chat.assistant_id = ?;

-- name: AssistantChatOwner :one
SELECT assistant_id FROM assistant_chats WHERE conversation_id = ?;

-- name: InsertAssistantChat :exec
INSERT INTO assistant_chats (assistant_id, conversation_id) VALUES (?, ?);

-- name: ListAssistantProjects :many
SELECT p.id, p.name, ws.workspace
FROM project_agents pa
JOIN projects p ON p.id = pa.project_id
JOIN project_workspaces ws ON ws.workspace = (
    SELECT home.workspace FROM project_workspaces home
    WHERE home.project_id = p.id ORDER BY home.attached_at, home.workspace LIMIT 1
)
WHERE pa.assistant_id = ? AND pa.removed_at IS NULL
ORDER BY p.name;

-- name: AssistantChatSourceRun :one
SELECT EXISTS (
    SELECT 1 FROM assistant_chats chat
    JOIN runs source ON source.conversation_id = chat.conversation_id
    WHERE chat.assistant_id = sqlc.arg(assistant_id) AND source.id = sqlc.arg(run_id) AND source.outcome = 'completed'
);

-- name: InsertAssistantChatWork :execrows
INSERT INTO assistant_chat_work (work_id, source_run_id, assistant_id, project_id, workspace)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT DO NOTHING;

-- name: AssistantChatWork :many
SELECT source_run_id, project_id, project_name, workspace, run_id, conversation_id, outcome, disposition FROM (
SELECT link.source_run_id, link.project_id, p.name AS project_name, link.workspace,
       session.id AS run_id, session.conversation_id, session.outcome, recovery.disposition, source.seq AS source_seq
FROM assistant_chats chat
JOIN runs source ON source.conversation_id = chat.conversation_id
JOIN assistant_chat_work link ON link.source_run_id = source.id AND link.assistant_id = chat.assistant_id
JOIN projects p ON p.id = link.project_id
JOIN project_agent_runs receipt ON receipt.request_id = 'project-assignment:' || link.work_id AND receipt.work_id = link.work_id
JOIN work_runs accepted ON accepted.client_request_id = receipt.request_id
    AND (receipt.run_id IS NULL OR receipt.run_id = accepted.run_id)
JOIN runs session ON session.id = accepted.run_id AND session.seq = 1
LEFT JOIN recoveries recovery ON recovery.run_id = session.id
WHERE chat.assistant_id = sqlc.arg(assistant)
UNION ALL
SELECT task.report_run_id, link.project_id, p.name, link.workspace,
       coalesce(task.run_id, previous.id), previous.conversation_id,
       CASE WHEN task.stopped = 1 THEN 'not_started' ELSE session.outcome END, recovery.disposition, source.seq
FROM assistant_continuations task
JOIN runs source ON source.id = task.report_run_id
JOIN project_session_replies report ON report.run_id = task.report_run_id
JOIN runs previous ON previous.id = report.session_run_id
JOIN project_work work ON work.conversation_id = previous.conversation_id
JOIN assistant_chat_work link ON link.work_id = work.id
JOIN projects p ON p.id = link.project_id
LEFT JOIN runs session ON session.id = task.run_id
LEFT JOIN recoveries recovery ON recovery.run_id = task.run_id
WHERE link.assistant_id = sqlc.arg(assistant) AND (task.run_id IS NOT NULL OR task.stopped = 1)
) ORDER BY source_seq, project_name;

-- name: LegacyAssistantAvatar :one
SELECT shape, material, color, custom_definition FROM assistant_avatars WHERE assistant_id = ?;

-- name: GetConversationSettings :one
SELECT name, machine, launch_choice FROM conversation_settings WHERE conversation_id = ?;

-- name: InsertConversationSettings :exec
INSERT INTO conversation_settings (conversation_id, name, machine, launch_choice) VALUES (?, ?, ?, ?);

-- name: SetConversationMachine :exec
INSERT INTO conversation_settings (conversation_id, name, machine, launch_choice) VALUES (?, '', ?, '')
ON CONFLICT(conversation_id) DO UPDATE SET machine = excluded.machine;

-- name: InsertRunMachineChoice :exec
INSERT INTO run_machine_choices (run_id, selector) VALUES (?, ?);

-- name: GetRunMachineChoice :one
SELECT selector FROM run_machine_choices WHERE run_id = ?;

-- name: InsertQueuedMessage :exec
INSERT INTO queued_messages (id, conversation_id, request_id, after_run_id, submitted, content, settings, notification, state, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(conversation_id), sqlc.arg(request_id), sqlc.arg(after_run_id), sqlc.arg(content), sqlc.arg(content), sqlc.arg(settings), sqlc.arg(notification), 'queued', sqlc.arg(now), sqlc.arg(now));

-- name: QueuedMessages :many
SELECT * FROM queued_messages WHERE conversation_id = ? ORDER BY seq;

-- name: QueuedMessageRequest :many
SELECT * FROM queued_messages WHERE request_id = ?;

-- name: NextQueuedMessage :many
SELECT * FROM queued_messages WHERE conversation_id = ? AND state = 'queued' ORDER BY seq LIMIT 1;

-- name: WaitingConversations :many
SELECT DISTINCT q.conversation_id, c.workspace FROM queued_messages q
JOIN conversations c ON c.id = q.conversation_id
WHERE q.state = 'queued' ORDER BY q.conversation_id;

-- name: EditQueuedMessage :execrows
UPDATE queued_messages SET content = ?, notification = 0, updated_at = ? WHERE id = ? AND state = 'queued';

-- name: DiscardQueuedMessage :execrows
UPDATE queued_messages SET state = 'discarded', updated_at = ? WHERE id = ? AND state = 'queued';

-- name: ReleaseQueuedMessage :execrows
UPDATE queued_messages SET released_after = ?, updated_at = ? WHERE id = ? AND state = 'queued';

-- name: HoldQueuedMessage :execrows
UPDATE queued_messages SET hold_reason = ?, released_after = '', updated_at = ? WHERE id = ? AND state = 'queued';

-- name: StartQueuedMessage :execrows
UPDATE queued_messages SET state = 'started', hold_reason = '', run_id = ?, updated_at = ? WHERE id = ? AND state = 'queued';
