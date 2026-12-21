-- NULL marks runs whose original request choices were not recorded.
-- An empty string records an omitted choice, not a resolved default.
ALTER TABLE run_model_targets ADD COLUMN requested_upstream TEXT;
ALTER TABLE run_model_targets ADD COLUMN requested_model TEXT;
ALTER TABLE run_model_targets ADD COLUMN requested_effort TEXT;
ALTER TABLE run_model_targets ADD COLUMN expected_run_id TEXT;
