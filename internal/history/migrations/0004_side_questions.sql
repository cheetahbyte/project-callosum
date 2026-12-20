-- A side question is a separate run that answers during a live run, for the
-- same agent. It names that run here; neither run's context includes the other.
ALTER TABLE work_runs ADD COLUMN side_of_run_id TEXT REFERENCES runs (id);
