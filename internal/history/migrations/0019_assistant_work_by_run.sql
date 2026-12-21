-- Listing threads asks, for every conversation, whether its first run is
-- assistant work. Without this index each answer scans assistant_work, so
-- opening a project slows with the saved history.
CREATE INDEX assistant_work_by_run ON assistant_work (run_id);
