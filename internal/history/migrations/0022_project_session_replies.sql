-- A proactive turn belongs to exactly one separately accepted assignment.
CREATE TABLE project_session_replies (
    run_id TEXT PRIMARY KEY NOT NULL REFERENCES runs(id),
    session_run_id TEXT NOT NULL UNIQUE REFERENCES runs(id)
) STRICT;
