-- Continuation and recovery. Operational tables still hold no payloads:
-- reply text, tool arguments and tool results live only in the context_*
-- tables, and only for runs that opted in to context retention.
ALTER TABLE work_runs ADD COLUMN format INTEGER NOT NULL DEFAULT 1;
ALTER TABLE work_runs ADD COLUMN retain_context INTEGER NOT NULL DEFAULT 0 CHECK (retain_context IN (0, 1));
ALTER TABLE work_runs ADD COLUMN client_request_id TEXT;
ALTER TABLE work_runs ADD COLUMN follows_run_id TEXT REFERENCES runs (id);
ALTER TABLE work_runs ADD COLUMN cancel_accepted_at INTEGER;

CREATE UNIQUE INDEX work_runs_by_client_request ON work_runs (client_request_id) WHERE client_request_id IS NOT NULL;

-- No uniqueness on (request_id, call_id): reconstruction tolerates duplicates.
ALTER TABLE operations ADD COLUMN position INTEGER;
ALTER TABLE operations ADD COLUMN args_sha256 TEXT;
ALTER TABLE operations ADD COLUMN attempt INTEGER NOT NULL DEFAULT 1;

-- NULL until a reply is committed with the request's settlement.
ALTER TABLE model_requests ADD COLUMN aborted INTEGER CHECK (aborted IN (0, 1));

-- The calls of a committed reply, without names as sent or arguments.
CREATE TABLE reply_calls (
    request_id TEXT NOT NULL REFERENCES model_requests (id),
    run_id     TEXT NOT NULL REFERENCES work_runs (run_id),
    position   INTEGER NOT NULL,
    call_id    TEXT NOT NULL,
    tool       TEXT NOT NULL,
    PRIMARY KEY (request_id, position)
) STRICT;

CREATE INDEX reply_calls_by_run ON reply_calls (run_id);

-- A recorded recovery decision. Run outcomes are never rewritten.
CREATE TABLE recoveries (
    run_id      TEXT PRIMARY KEY REFERENCES work_runs (run_id),
    disposition TEXT NOT NULL CHECK (disposition IN ('interrupted', 'stopped')),
    confirmed   INTEGER NOT NULL,
    unknown     INTEGER NOT NULL,
    not_started INTEGER NOT NULL,
    instance_id TEXT NOT NULL,
    decided_at  INTEGER NOT NULL
) STRICT;

-- Transcript side, for retained runs only. calls is a JSON array of
-- {"position", "name", "arguments"} with arguments as sent, in a string.
CREATE TABLE context_replies (
    request_id TEXT PRIMARY KEY REFERENCES model_requests (id),
    run_id     TEXT NOT NULL REFERENCES work_runs (run_id),
    text       TEXT NOT NULL,
    aborted    INTEGER NOT NULL CHECK (aborted IN (0, 1)),
    calls      TEXT NOT NULL
) STRICT;

CREATE INDEX context_replies_by_run ON context_replies (run_id);

CREATE TABLE context_results (
    operation_id TEXT PRIMARY KEY REFERENCES operations (id),
    run_id       TEXT NOT NULL REFERENCES work_runs (run_id),
    content      TEXT NOT NULL,
    is_error     INTEGER NOT NULL CHECK (is_error IN (0, 1))
) STRICT;

CREATE INDEX context_results_by_run ON context_results (run_id);
