CREATE TABLE user_questions (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs (id),
    origin TEXT NOT NULL REFERENCES conversations (id),
    payload TEXT NOT NULL,
    answer TEXT,
    closed INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1))
) STRICT;

CREATE INDEX waiting_user_questions ON user_questions (run_id) WHERE closed = 0 AND answer IS NULL;
