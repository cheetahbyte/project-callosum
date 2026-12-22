-- Files sent with a run's prompt (spec 0069). Their content is stored by hash
-- in attachments/ of the data directory.
CREATE TABLE run_attachments (
    run_id   TEXT NOT NULL REFERENCES runs (id),
    position INTEGER NOT NULL,
    sha256   TEXT NOT NULL,
    name     TEXT NOT NULL,
    mime     TEXT NOT NULL,
    size     INTEGER NOT NULL,
    PRIMARY KEY (run_id, position)
) STRICT;
