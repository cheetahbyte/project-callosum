-- Project agency (spec 0035): a project spans the workspaces attached to
-- it; assistants may be associated with it as project agents. Nothing here
-- shares memory, moves earlier runs or creates an agent.
CREATE TABLE projects (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL
) STRICT;

-- A workspace (one checkout) belongs to at most one project.
CREATE TABLE project_workspaces (
    workspace   TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects (id),
    attached_at INTEGER NOT NULL
) STRICT;

CREATE INDEX project_workspaces_by_project ON project_workspaces (project_id, attached_at);

-- An association of an assistant with a project. Removing it keeps the row
-- and the agent's work; associating the assistant again adds a new row.
CREATE TABLE project_agents (
    id           TEXT PRIMARY KEY,
    project_id   TEXT NOT NULL REFERENCES projects (id),
    assistant_id TEXT NOT NULL REFERENCES assistants (id),
    added_at     INTEGER NOT NULL,
    removed_at   INTEGER
) STRICT;

CREATE UNIQUE INDEX project_agents_active ON project_agents (project_id, assistant_id) WHERE removed_at IS NULL;
CREATE INDEX project_agents_by_project ON project_agents (project_id, added_at);

-- What a project agent became responsible for: an assignment starts a new
-- conversation (linked once its first run is accepted); a takeover names a
-- saved conversation and, in from_run_id, its latest run at that moment.
-- The latest row of a conversation names the agent responsible for its
-- next step. Earlier runs keep their attribution.
CREATE TABLE project_work (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects (id),
    assistant_id    TEXT NOT NULL REFERENCES assistants (id),
    kind            TEXT NOT NULL CHECK (kind IN ('assignment', 'takeover')),
    workspace       TEXT NOT NULL,
    conversation_id TEXT REFERENCES conversations (id),
    from_run_id     TEXT REFERENCES runs (id),
    created_at      INTEGER NOT NULL,
    CHECK (kind = 'assignment' OR conversation_id IS NOT NULL)
) STRICT;

CREATE INDEX project_work_by_agent ON project_work (project_id, assistant_id, created_at);
CREATE INDEX project_work_by_conversation ON project_work (conversation_id, created_at);

-- Each run a project agent was asked to perform, by its client request ID;
-- run_id links the run once it is accepted. A run absent here is not a
-- project agent's.
CREATE TABLE project_agent_runs (
    request_id  TEXT PRIMARY KEY,
    work_id     TEXT NOT NULL REFERENCES project_work (id),
    run_id      TEXT UNIQUE REFERENCES runs (id),
    recorded_at INTEGER NOT NULL
) STRICT;

CREATE INDEX project_agent_runs_by_work ON project_agent_runs (work_id, recorded_at);
