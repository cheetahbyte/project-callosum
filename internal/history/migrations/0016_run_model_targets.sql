-- Old runs inherit the conversation's original target. Only new runs
-- carry a per-run target; the conversation's original binding never changes.
CREATE TABLE run_model_targets (
    run_id TEXT PRIMARY KEY NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    upstream TEXT NOT NULL,
    model TEXT NOT NULL,
    effort TEXT NOT NULL
) STRICT;
