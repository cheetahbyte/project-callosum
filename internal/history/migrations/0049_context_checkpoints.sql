CREATE TABLE context_checkpoints (
    conversation_id TEXT NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    through_run_id  TEXT NOT NULL PRIMARY KEY REFERENCES runs (id) ON DELETE CASCADE,
    summary         TEXT NOT NULL,
    created_at      INTEGER NOT NULL
) STRICT;

CREATE INDEX context_checkpoints_by_conversation ON context_checkpoints (conversation_id);
