-- Durable interval and the last occurrence in spec 0038. The generation
-- fences a poll that read the schedule before it was disabled and recreated.
CREATE TABLE assistant_repeats (
    responsibility_id TEXT PRIMARY KEY REFERENCES assistant_responsibilities (id),
    generation        TEXT NOT NULL,
    every_ns          INTEGER NOT NULL CHECK (every_ns > 0),
    timeout_ns        INTEGER NOT NULL CHECK (timeout_ns > 0),
    next_at           INTEGER NOT NULL,
    last_trigger_id   TEXT NOT NULL DEFAULT '',
    last_status       TEXT NOT NULL DEFAULT ''
) STRICT;

-- A claimed occurrence is not an explicitly resubmittable trigger. Keep that
-- fact with the work even once the schedule is disabled or advances again.
ALTER TABLE assistant_work ADD COLUMN recurring INTEGER NOT NULL DEFAULT 0 CHECK (recurring IN (0, 1));
