CREATE TABLE assistant_continuations (
    report_run_id TEXT PRIMARY KEY REFERENCES project_session_replies(run_id),
    source_run_id TEXT NOT NULL REFERENCES runs(id),
    owner_workspace TEXT NOT NULL,
    next_step TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    evidence TEXT NOT NULL,
    questions INTEGER NOT NULL,
    run_id TEXT UNIQUE REFERENCES runs(id),
    stopped INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX pending_assistant_continuations ON assistant_continuations(owner_workspace)
    WHERE run_id IS NULL AND stopped = 0;
