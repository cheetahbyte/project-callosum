-- A context mask selects what later model requests of a conversation send
-- for one tool result: a fixed line with a handle instead of the result.
-- It is an event recorded with the request that first sent the mask, and
-- holds no payload. The masked operation, its result in context_results
-- and its reply are never changed; context_recall reads the result there.
CREATE TABLE context_masks (
    operation_id   TEXT PRIMARY KEY REFERENCES operations (id),
    run_id         TEXT NOT NULL REFERENCES work_runs (run_id),     -- the run of the masked operation
    request_id     TEXT NOT NULL REFERENCES model_requests (id),    -- the request that first sent the mask
    masking_run_id TEXT NOT NULL REFERENCES work_runs (run_id),     -- that request's run
    bytes          INTEGER NOT NULL CHECK (bytes > 0),              -- size of the original result
    masked_at      INTEGER NOT NULL
) STRICT;

CREATE INDEX context_masks_by_run ON context_masks (run_id);
