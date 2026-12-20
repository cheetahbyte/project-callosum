-- Work history: operational records linked to runs. These tables never hold
-- prompts, answers, tool arguments, file contents, commands or output.
CREATE TABLE work_runs (
    run_id          TEXT PRIMARY KEY REFERENCES runs (id),
    agent_id        TEXT NOT NULL,
    instance_id     TEXT NOT NULL,
    computer        TEXT NOT NULL CHECK (computer = 'local'),
    initiator       TEXT NOT NULL CHECK (initiator = 'user'),
    instruction_seq INTEGER NOT NULL,
    provider        TEXT NOT NULL,
    state           TEXT NOT NULL CHECK (state IN ('running', 'stopping', 'completed', 'incomplete', 'cancelled', 'failed')),
    next_seq        INTEGER NOT NULL
) STRICT;

CREATE TABLE grants (
    id         TEXT PRIMARY KEY,
    run_id     TEXT NOT NULL UNIQUE REFERENCES work_runs (run_id),
    seq        INTEGER NOT NULL,
    mode       TEXT NOT NULL CHECK (mode IN ('none', 'read_only', 'allow_write', 'allow_native')),
    scope      TEXT NOT NULL CHECK (scope IN ('workspace', 'unrestricted')),
    root       TEXT NOT NULL,
    bounded    INTEGER NOT NULL CHECK (bounded IN (0, 1)),
    granter    TEXT NOT NULL,
    via        TEXT NOT NULL CHECK (via = 'cli_flag'),
    duration   TEXT NOT NULL CHECK (duration = 'run'),
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE model_requests (
    id                 TEXT PRIMARY KEY,
    run_id             TEXT NOT NULL REFERENCES work_runs (run_id),
    seq                INTEGER NOT NULL,
    number             INTEGER NOT NULL,
    started_at         INTEGER NOT NULL,
    finished_at        INTEGER,
    outcome            TEXT CHECK (outcome IN ('completed', 'incomplete', 'cancelled', 'failed')),
    upstream           TEXT CHECK (upstream IN ('not_dispatched', 'reported', 'unknown')),
    finish_reason      TEXT,
    input_tokens       INTEGER,
    output_tokens      INTEGER,
    cache_read_tokens  INTEGER,
    cache_write_tokens INTEGER,
    UNIQUE (run_id, seq),
    UNIQUE (run_id, number)
) STRICT;

-- A NULL effect means the operation never settled; it reads as unknown.
CREATE TABLE operations (
    id            TEXT PRIMARY KEY,
    run_id        TEXT NOT NULL REFERENCES work_runs (run_id),
    seq           INTEGER NOT NULL,
    request_id    TEXT NOT NULL REFERENCES model_requests (id),
    call_id       TEXT NOT NULL,
    tool          TEXT NOT NULL,
    decision      TEXT NOT NULL CHECK (decision IN ('allowed', 'denied', 'rejected')),
    grant_id      TEXT NOT NULL REFERENCES grants (id),
    before_sha256 TEXT,
    before_size   INTEGER,
    started_at    INTEGER NOT NULL,
    settled_at    INTEGER,
    outcome       TEXT CHECK (outcome IN ('ok', 'error', 'rejected', 'denied', 'cancelled')),
    effect        TEXT CHECK (effect IN ('none', 'confirmed', 'unknown', 'untracked')),
    shell_status  TEXT,
    exit_code     INTEGER,
    UNIQUE (run_id, seq)
) STRICT;

CREATE TABLE workspace_changes (
    operation_id  TEXT PRIMARY KEY REFERENCES operations (id),
    run_id        TEXT NOT NULL REFERENCES work_runs (run_id),
    seq           INTEGER NOT NULL,
    path          TEXT NOT NULL,
    created       INTEGER NOT NULL CHECK (created IN (0, 1)),
    before_sha256 TEXT,
    before_size   INTEGER,
    after_sha256  TEXT NOT NULL,
    after_size    INTEGER NOT NULL,
    CHECK ((created = 1) = (before_sha256 IS NULL)),
    UNIQUE (run_id, seq)
) STRICT;

CREATE INDEX workspace_changes_by_path ON workspace_changes (path);
