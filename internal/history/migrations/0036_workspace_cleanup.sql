CREATE TABLE managed_checkouts (
    seq            INTEGER PRIMARY KEY,
    id             TEXT NOT NULL UNIQUE,
    path           TEXT NOT NULL UNIQUE,
    repository     TEXT NOT NULL,
    branch         TEXT NOT NULL,
    base           TEXT NOT NULL,
    creation       TEXT NOT NULL,
    created_at     INTEGER NOT NULL,
    kept           INTEGER NOT NULL CHECK (kept IN (0, 1)),
    eligible_since INTEGER,
    eligible_key   TEXT NOT NULL DEFAULT '',
    checked_at     INTEGER,
    reason         TEXT NOT NULL,
    CHECK ((eligible_since IS NULL) = (eligible_key = '')),
    CHECK (kept = 0 OR eligible_since IS NULL)
) STRICT;

CREATE INDEX managed_checkouts_by_repository ON managed_checkouts (repository, seq);

CREATE TABLE cleanup_policies (
    repository        TEXT PRIMARY KEY,
    enabled           INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    target            TEXT NOT NULL,
    grace_ns          INTEGER NOT NULL CHECK (grace_ns >= 0),
    delete_branch     INTEGER NOT NULL CHECK (delete_branch IN (0, 1)),
    github            INTEGER NOT NULL CHECK (github IN (0, 1)),
    github_repository TEXT NOT NULL,
    revision          INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
) STRICT;

CREATE TABLE checkout_retirements (
    seq           INTEGER PRIMARY KEY,
    id            TEXT NOT NULL UNIQUE,
    checkout_id   TEXT NOT NULL REFERENCES managed_checkouts (id),
    repository    TEXT NOT NULL,
    path          TEXT NOT NULL,
    recovery      TEXT NOT NULL,
    branch        TEXT NOT NULL,
    tip           TEXT NOT NULL,
    target        TEXT NOT NULL,
    target_commit TEXT NOT NULL,
    evidence      TEXT NOT NULL,
    proof         TEXT NOT NULL,
    state         TEXT NOT NULL CHECK (state IN ('retiring', 'retired', 'partial', 'abandoned', 'restored')),
    delete_branch INTEGER NOT NULL CHECK (delete_branch IN (0, 1)),
    started_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX checkout_retirements_active ON checkout_retirements (path) WHERE state IN ('retiring', 'retired', 'partial');

CREATE TABLE checkout_retirement_steps (
    retirement_id TEXT NOT NULL REFERENCES checkout_retirements (id),
    seq           INTEGER NOT NULL,
    name          TEXT NOT NULL,
    outcome       TEXT NOT NULL,
    detail        TEXT NOT NULL,
    at            INTEGER NOT NULL,
    PRIMARY KEY (retirement_id, seq)
) STRICT;

-- Every writer, in the transaction of its insertion, sees a retired
-- workspace. The message is matched to a typed refusal.
CREATE TRIGGER runs_workspace_retired BEFORE INSERT ON runs
WHEN EXISTS (
    SELECT 1 FROM conversations c
    JOIN checkout_retirements r ON r.path = c.workspace OR substr(c.workspace, 1, length(r.path) + 1) = r.path || '/'
    WHERE c.id = NEW.conversation_id AND r.state IN ('retiring', 'retired', 'partial')
)
BEGIN
    SELECT RAISE(ABORT, 'callosum: workspace retired');
END;

CREATE TRIGGER jobs_workspace_retired BEFORE INSERT ON jobs
WHEN EXISTS (SELECT 1 FROM checkout_retirements r WHERE (r.path = NEW.workspace OR substr(NEW.workspace, 1, length(r.path) + 1) = r.path || '/') AND r.state IN ('retiring', 'retired', 'partial'))
BEGIN
    SELECT RAISE(ABORT, 'callosum: workspace retired');
END;

CREATE TRIGGER automation_runs_workspace_retired BEFORE INSERT ON automation_runs
WHEN EXISTS (SELECT 1 FROM checkout_retirements r WHERE (r.path = NEW.workspace OR substr(NEW.workspace, 1, length(r.path) + 1) = r.path || '/') AND r.state IN ('retiring', 'retired', 'partial'))
BEGIN
    SELECT RAISE(ABORT, 'callosum: workspace retired');
END;
CREATE TRIGGER queued_messages_workspace_retired BEFORE INSERT ON queued_messages
WHEN EXISTS (
    SELECT 1 FROM conversations c
    JOIN checkout_retirements r ON r.path = c.workspace OR substr(c.workspace, 1, length(r.path) + 1) = r.path || '/'
    WHERE c.id = NEW.conversation_id AND r.state IN ('retiring', 'retired', 'partial')
)
BEGIN
    SELECT RAISE(ABORT, 'callosum: workspace retired');
END;
