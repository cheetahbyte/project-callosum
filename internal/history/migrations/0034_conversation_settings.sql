CREATE TABLE conversation_settings (
    conversation_id TEXT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    machine TEXT NOT NULL,
    launch_choice TEXT NOT NULL
);

CREATE TABLE run_machine_choices (
    run_id TEXT PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
    selector TEXT NOT NULL
);

-- Preserve source links while allowing several conversations per project and turn.
CREATE TABLE assistant_chat_work_new (
    work_id TEXT PRIMARY KEY NOT NULL,
    source_run_id TEXT NOT NULL REFERENCES runs (id),
    assistant_id TEXT NOT NULL REFERENCES assistants (id),
    project_id TEXT NOT NULL REFERENCES projects (id),
    workspace TEXT NOT NULL
) STRICT;
INSERT INTO assistant_chat_work_new (work_id, source_run_id, assistant_id, project_id, workspace)
SELECT work_id, source_run_id, assistant_id, project_id, workspace FROM assistant_chat_work;
DROP TABLE assistant_chat_work;
ALTER TABLE assistant_chat_work_new RENAME TO assistant_chat_work;
CREATE INDEX assistant_chat_work_source_project ON assistant_chat_work (source_run_id, project_id);
