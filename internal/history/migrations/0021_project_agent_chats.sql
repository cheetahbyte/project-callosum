-- A dedicated chat keeps the same project work identity on rejoining.
CREATE TABLE project_agent_chats (
    project_id TEXT NOT NULL REFERENCES projects(id),
    assistant_id TEXT NOT NULL REFERENCES assistants(id),
    work_id TEXT NOT NULL UNIQUE REFERENCES project_work(id),
    PRIMARY KEY (project_id, assistant_id)
) STRICT;
