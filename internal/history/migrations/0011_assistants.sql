-- Persistent assistants (spec 0021): a named identity with explicit,
-- scoped memory and responsibilities whose work is ordinary agent runs in
-- this history. Nothing here grants, approves or schedules anything.
CREATE TABLE assistants (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at INTEGER NOT NULL
) STRICT;

-- A responsibility belongs to the workspace it was assigned in. An ended one
-- admits no new work.
CREATE TABLE assistant_responsibilities (
    id           TEXT PRIMARY KEY,
    assistant_id TEXT NOT NULL REFERENCES assistants (id),
    workspace    TEXT NOT NULL,
    objective    TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    ended_at     INTEGER
) STRICT;

CREATE INDEX assistant_responsibilities_by_assistant ON assistant_responsibilities (assistant_id, created_at);

-- Memory is scoped to the assistant (no responsibility) or to one of its
-- responsibilities. Forgetting removes the text and keeps a tombstone.
CREATE TABLE assistant_memory (
    id                TEXT PRIMARY KEY,
    assistant_id      TEXT NOT NULL REFERENCES assistants (id),
    responsibility_id TEXT REFERENCES assistant_responsibilities (id),
    text              TEXT,
    created_at        INTEGER NOT NULL,
    forgotten_at      INTEGER,
    CHECK ((text IS NULL) = (forgotten_at IS NOT NULL))
) STRICT;

CREATE INDEX assistant_memory_by_assistant ON assistant_memory (assistant_id, created_at);

-- One explicit trigger of a responsibility. request_id is the client
-- request ID of the agent run it starts; run_id and conversation_id link
-- that run once it is accepted.
CREATE TABLE assistant_work (
    id                TEXT PRIMARY KEY,
    assistant_id      TEXT NOT NULL REFERENCES assistants (id),
    responsibility_id TEXT NOT NULL REFERENCES assistant_responsibilities (id),
    request_id        TEXT NOT NULL UNIQUE,
    triggered_at      INTEGER NOT NULL,
    run_id            TEXT REFERENCES runs (id),
    conversation_id   TEXT REFERENCES conversations (id),
    CHECK ((run_id IS NULL) = (conversation_id IS NULL))
) STRICT;

CREATE INDEX assistant_work_by_responsibility ON assistant_work (responsibility_id, triggered_at);
