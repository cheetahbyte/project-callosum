-- Work an assistant's main conversation turn started in an assigned project.
CREATE TABLE assistant_chat_work (
    work_id TEXT PRIMARY KEY NOT NULL,
    source_run_id TEXT NOT NULL REFERENCES runs (id),
    assistant_id TEXT NOT NULL REFERENCES assistants (id),
    project_id TEXT NOT NULL REFERENCES projects (id),
    workspace TEXT NOT NULL,
    UNIQUE (source_run_id, project_id)
) STRICT;
