-- Automation runs (spec 0015): one scheduled command each, with no agent,
-- conversation, model, usage or grant (ADR 0011). A row carries both the
-- run lifecycle (state, outcome) and the automation facts: trigger, command
-- fingerprint, bindings, launch intent, accepted cancellation, settlement
-- and recovery decision. It never holds the argument vector, the command or
-- its output.
CREATE TABLE automation_runs (
    id                   TEXT PRIMARY KEY,
    client_request_id    TEXT NOT NULL UNIQUE,
    workspace            TEXT NOT NULL,
    instance_id          TEXT NOT NULL,
    computer             TEXT NOT NULL,
    os_user              TEXT NOT NULL,
    fingerprint          TEXT NOT NULL CHECK (length(fingerprint) = 64),
    trigger_at           INTEGER NOT NULL,
    deadline             INTEGER NOT NULL CHECK (deadline > trigger_at),
    timeout_ns           INTEGER NOT NULL CHECK (timeout_ns > 0),
    state                TEXT NOT NULL CHECK (state IN ('waiting', 'launching', 'stopping', 'completed', 'incomplete', 'cancelled', 'failed')),
    started_at           INTEGER NOT NULL,
    intent_at            INTEGER,
    stopping_at          INTEGER,
    finished_at          INTEGER,
    outcome              TEXT CHECK (outcome IN ('completed', 'incomplete', 'cancelled', 'failed')),
    disposition          TEXT CHECK (disposition IN ('missed', 'refused', 'not_started', 'launch_failed', 'exited', 'timeout', 'stopped', 'unknown')),
    reason               TEXT CHECK (length(reason) <= 256),
    launched             INTEGER CHECK (launched IN (0, 1)),
    exit_code            INTEGER,
    recovery_disposition TEXT CHECK (recovery_disposition IN ('interrupted', 'stopped')),
    recovery_launch      TEXT CHECK (recovery_launch IN ('not_started', 'unknown')),
    recovery_decided_at  INTEGER,
    recovery_instance_id TEXT,
    -- Settlement and the terminal outcome are written together, once.
    CHECK ((outcome IS NULL) = (finished_at IS NULL)),
    CHECK ((outcome IS NULL) = (disposition IS NULL)),
    CHECK ((outcome IS NULL) = (launched IS NULL)),
    CHECK (outcome IS NULL OR state = outcome),
    CHECK (exit_code IS NULL OR disposition = 'exited'),
    -- Nothing launches without a committed intent.
    CHECK (launched IS NOT 1 OR intent_at IS NOT NULL),
    -- A recovery decision is recorded whole, only for an unfinished run.
    CHECK ((recovery_disposition IS NULL) = (recovery_launch IS NULL)),
    CHECK ((recovery_disposition IS NULL) = (recovery_decided_at IS NULL)),
    CHECK ((recovery_disposition IS NULL) = (recovery_instance_id IS NULL)),
    CHECK (recovery_disposition IS NULL OR outcome IS NULL)
) STRICT;

-- Request IDs are unique across turns, steering and automation runs.
-- Acceptance of an automation run checks the other two in its transaction;
-- these triggers make turns and steering refuse an automation run's ID,
-- for every writer. The message is matched to a typed refusal.
CREATE TRIGGER work_runs_request_not_automation BEFORE INSERT ON work_runs
WHEN NEW.client_request_id IS NOT NULL
 AND EXISTS (SELECT 1 FROM automation_runs WHERE client_request_id = NEW.client_request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;

CREATE TRIGGER steering_request_not_automation BEFORE INSERT ON steering
WHEN EXISTS (SELECT 1 FROM automation_runs WHERE client_request_id = NEW.client_request_id)
BEGIN
    SELECT RAISE(ABORT, 'callosum: request ID reused by an automation run');
END;
