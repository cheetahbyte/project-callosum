-- A side run is a question (ask) or a contextual follow-up (resume during
-- live work). Side runs recorded before this migration were questions.
ALTER TABLE work_runs ADD COLUMN side_kind TEXT CHECK (side_kind IN ('question', 'follow_up'));
UPDATE work_runs SET side_kind = 'question' WHERE side_of_run_id IS NOT NULL;

-- Set once a final reply found no pending steering: the run is completing
-- and accepts no more steering.
ALTER TABLE work_runs ADD COLUMN closing_at INTEGER;

-- Transcript side: the payload-free snapshot of a live run that a follow-up
-- was answered from, sent again when the follow-up conversation continues.
CREATE TABLE context_snapshots (
    run_id  TEXT PRIMARY KEY REFERENCES work_runs (run_id),
    content TEXT NOT NULL
) STRICT;

-- Transcript side: explicit corrections of a live run, in acceptance order.
-- Pending until a model request delivers them; a run that ends without
-- delivering one leaves it undelivered.
CREATE TABLE steering (
    id                   TEXT PRIMARY KEY,
    run_id               TEXT NOT NULL REFERENCES work_runs (run_id),
    seq                  INTEGER NOT NULL,
    content              TEXT NOT NULL,
    client_request_id    TEXT NOT NULL UNIQUE,
    accepted_at          INTEGER NOT NULL,
    delivered_request_id TEXT REFERENCES model_requests (id),
    delivered_at         INTEGER,
    UNIQUE (run_id, seq)
) STRICT;
