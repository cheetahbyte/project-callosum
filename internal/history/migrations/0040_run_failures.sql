CREATE TABLE run_failures (
    run_id  TEXT PRIMARY KEY REFERENCES runs (id),
    message TEXT NOT NULL
) STRICT;
