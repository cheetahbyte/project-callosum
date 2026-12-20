-- Delegation: a parent run hands a brief to a child run in a new
-- conversation. The brief is the child's user message (transcript side);
-- this operational link holds only its SHA-256. A child's grant keeps
-- grants.via = 'cli_flag' and work_runs.initiator = 'user' as stored, since
-- changing those CHECKs needs a table rebuild: parent_grant_id records the
-- grant it was derived from, and reads report the derivation.
CREATE TABLE delegations (
    child_run_id     TEXT PRIMARY KEY REFERENCES work_runs (run_id),
    parent_run_id    TEXT NOT NULL REFERENCES work_runs (run_id),
    root_run_id      TEXT NOT NULL REFERENCES work_runs (run_id),
    depth            INTEGER NOT NULL CHECK (depth IN (1, 2)),
    allow_delegation INTEGER NOT NULL CHECK (allow_delegation IN (0, 1)),
    request_id       TEXT NOT NULL REFERENCES model_requests (id),
    call_id          TEXT NOT NULL,
    operation_id     TEXT NOT NULL UNIQUE REFERENCES operations (id),
    parent_grant_id  TEXT NOT NULL REFERENCES grants (id),
    brief_sha256     TEXT NOT NULL,
    objective_rev    INTEGER NOT NULL,
    accepted_at      INTEGER NOT NULL,
    UNIQUE (parent_run_id, request_id, call_id),
    CHECK (depth = 1 OR allow_delegation = 0)
) STRICT;
CREATE INDEX delegations_by_parent ON delegations (parent_run_id);
CREATE INDEX delegations_by_root ON delegations (root_run_id);

-- Transcript side: the bounded result or safe failure summary for the direct parent.
CREATE TABLE delegation_notices (
    child_run_id         TEXT PRIMARY KEY REFERENCES delegations (child_run_id),
    parent_run_id        TEXT NOT NULL REFERENCES work_runs (run_id),
    outcome              TEXT NOT NULL CHECK (outcome IN ('completed', 'incomplete', 'cancelled', 'failed', 'interrupted', 'stopped')),
    summary              TEXT NOT NULL,
    recorded_at          INTEGER NOT NULL,
    delivered_request_id TEXT REFERENCES model_requests (id),
    delivered_at         INTEGER,
    superseded           INTEGER CHECK (superseded IN (0, 1))
) STRICT;
CREATE INDEX delegation_notices_by_parent ON delegation_notices (parent_run_id);
