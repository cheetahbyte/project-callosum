CREATE TABLE assistant_event_rules (
    id                TEXT PRIMARY KEY,
    workspace         TEXT NOT NULL,
    responsibility_id TEXT NOT NULL REFERENCES assistant_responsibilities (id),
    kind              TEXT NOT NULL,
    subject           TEXT NOT NULL,
    created_at        INTEGER NOT NULL
) STRICT;

CREATE INDEX assistant_event_rules_by_workspace ON assistant_event_rules (workspace, created_at);

CREATE TABLE assistant_event_rule_sources (
    rule_id TEXT NOT NULL REFERENCES assistant_event_rules (id) ON DELETE CASCADE,
    source  TEXT NOT NULL,
    PRIMARY KEY (rule_id, source)
) STRICT;

CREATE TABLE assistant_events (
    id          TEXT PRIMARY KEY,
    workspace   TEXT NOT NULL,
    source      TEXT NOT NULL,
    kind        TEXT NOT NULL,
    subject     TEXT NOT NULL,
    dedupe_key  TEXT NOT NULL,
    link        TEXT NOT NULL,
    summary     TEXT NOT NULL,
    received_at INTEGER NOT NULL,
    UNIQUE (workspace, source, dedupe_key)
) STRICT;

CREATE TABLE assistant_event_deliveries (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id          TEXT NOT NULL REFERENCES assistant_events (id),
    rule_id           TEXT NOT NULL,
    responsibility_id TEXT NOT NULL,
    trigger_id        TEXT NOT NULL,
    disposition       TEXT NOT NULL CHECK (disposition IN ('unmatched', 'matched', 'duplicate', 'refused', 'started')),
    reason            TEXT NOT NULL,
    delivered_at      INTEGER NOT NULL
) STRICT;

CREATE INDEX assistant_event_deliveries_by_event ON assistant_event_deliveries (event_id);
CREATE INDEX assistant_event_deliveries_by_trigger ON assistant_event_deliveries (trigger_id, id);
