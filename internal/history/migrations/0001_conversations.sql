-- Transcript (messages) is kept apart from operational metadata (runs).
CREATE TABLE conversations (
    id         TEXT PRIMARY KEY,
    workspace  TEXT NOT NULL,
    endpoint   TEXT NOT NULL,
    upstream   TEXT NOT NULL,
    model      TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    activity   INTEGER NOT NULL UNIQUE
) STRICT;

CREATE INDEX conversations_by_workspace ON conversations (workspace, activity DESC);

CREATE TABLE runs (
    id              TEXT PRIMARY KEY,
    conversation_id TEXT NOT NULL REFERENCES conversations (id),
    seq             INTEGER NOT NULL,
    started_at      INTEGER NOT NULL,
    finished_at     INTEGER,
    outcome         TEXT CHECK (outcome IN ('completed', 'incomplete', 'cancelled', 'failed')),
    UNIQUE (conversation_id, seq)
) STRICT;

CREATE TABLE messages (
    conversation_id TEXT NOT NULL REFERENCES conversations (id),
    seq             INTEGER NOT NULL,
    run_id          TEXT NOT NULL REFERENCES runs (id),
    role            TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
    content         TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    PRIMARY KEY (conversation_id, seq),
    UNIQUE (run_id, role)
) STRICT;
