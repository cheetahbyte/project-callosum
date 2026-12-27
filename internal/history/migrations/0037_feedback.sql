CREATE TABLE feedback (
    seq                    INTEGER PRIMARY KEY,
    id                     TEXT NOT NULL UNIQUE,
    recorded_at            INTEGER NOT NULL,
    kind                   TEXT NOT NULL CHECK (kind IN ('agent', 'user')),
    problem                TEXT NOT NULL,
    workaround             TEXT NOT NULL,
    suggestion             TEXT NOT NULL,
    workspace              TEXT NOT NULL,
    conversation_id        TEXT NOT NULL,
    run_id                 TEXT NOT NULL,
    root_run_id            TEXT NOT NULL,
    parent_conversation_id TEXT NOT NULL,
    assistant_id           TEXT NOT NULL
) STRICT;

CREATE INDEX feedback_by_workspace ON feedback (workspace, seq);
