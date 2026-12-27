CREATE TABLE queued_messages (
    seq             INTEGER PRIMARY KEY AUTOINCREMENT,
    id              TEXT NOT NULL UNIQUE,
    conversation_id TEXT NOT NULL REFERENCES conversations (id),
    request_id      TEXT NOT NULL UNIQUE,
    after_run_id    TEXT NOT NULL REFERENCES runs (id),
    submitted       TEXT NOT NULL,
    content         TEXT NOT NULL,
    state           TEXT NOT NULL CHECK (state IN ('queued', 'started', 'discarded')),
    hold_reason     TEXT NOT NULL DEFAULT '',
    released_after  TEXT NOT NULL DEFAULT '',
    run_id          TEXT UNIQUE REFERENCES runs (id) DEFERRABLE INITIALLY DEFERRED,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    CHECK ((state = 'started') = (run_id IS NOT NULL))
) STRICT;

CREATE INDEX queued_messages_by_conversation ON queued_messages (conversation_id, seq);
CREATE INDEX queued_messages_waiting ON queued_messages (conversation_id, seq) WHERE state = 'queued';

CREATE TRIGGER queued_messages_workspace_retired BEFORE INSERT ON queued_messages
WHEN EXISTS (
    SELECT 1 FROM conversations c
    JOIN checkout_retirements r ON r.path = c.workspace OR substr(c.workspace, 1, length(r.path) + 1) = r.path || '/'
    WHERE c.id = NEW.conversation_id AND r.state IN ('retiring', 'retired', 'partial')
)
BEGIN
    SELECT RAISE(ABORT, 'callosum: workspace retired');
END;

-- A queued message names its run just before that run is inserted. Any other
-- run of the conversation is refused while messages wait.
CREATE TRIGGER runs_queue_pending BEFORE INSERT ON runs
WHEN EXISTS (SELECT 1 FROM queued_messages WHERE conversation_id = NEW.conversation_id AND state = 'queued')
    AND NOT EXISTS (SELECT 1 FROM queued_messages WHERE run_id = NEW.id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: messages queued');
END;

CREATE TRIGGER work_runs_request_queued BEFORE INSERT ON work_runs
WHEN EXISTS (SELECT 1 FROM queued_messages WHERE request_id = NEW.client_request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;

CREATE TRIGGER steering_request_queued BEFORE INSERT ON steering
WHEN EXISTS (SELECT 1 FROM queued_messages WHERE request_id = NEW.client_request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;

CREATE TRIGGER automation_runs_request_queued BEFORE INSERT ON automation_runs
WHEN EXISTS (SELECT 1 FROM queued_messages WHERE request_id = NEW.client_request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;

CREATE TRIGGER queued_messages_request_not_automation BEFORE INSERT ON queued_messages
WHEN EXISTS (SELECT 1 FROM automation_runs WHERE client_request_id = NEW.request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;
