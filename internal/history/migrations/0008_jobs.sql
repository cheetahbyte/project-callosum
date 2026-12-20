-- Background jobs: commands a user starts explicitly, without a model, that
-- a runtime instance owns from acceptance to settlement. Like the work
-- history, this table never holds the command line or its output: only a
-- digest of the command, the grant it ran under and how it ended. A row
-- without a terminal state whose owner is gone is shown as unknown; nothing
-- here is ever started again.
CREATE TABLE jobs (
    id                TEXT PRIMARY KEY,
    workspace         TEXT NOT NULL,
    instance_id       TEXT NOT NULL,
    computer          TEXT NOT NULL CHECK (computer = 'local'),
    initiator         TEXT NOT NULL CHECK (initiator = 'user'),
    grant_mode        TEXT NOT NULL CHECK (grant_mode = 'allow_native'),
    granter           TEXT NOT NULL,
    grant_via         TEXT NOT NULL,
    command_sha256    TEXT NOT NULL,
    timeout_ns        INTEGER NOT NULL CHECK (timeout_ns > 0),
    state             TEXT NOT NULL CHECK (state IN ('accepted', 'running', 'exited', 'stopped', 'timed_out', 'launch_failed')),
    pid               INTEGER,
    exit_code         INTEGER,
    output_bytes      INTEGER,
    output_incomplete INTEGER NOT NULL DEFAULT 0 CHECK (output_incomplete IN (0, 1)),
    accepted_at       INTEGER NOT NULL,
    started_at        INTEGER,
    stop_requested_at INTEGER,
    ended_at          INTEGER
) STRICT;

CREATE INDEX jobs_by_workspace ON jobs (workspace, accepted_at DESC);
