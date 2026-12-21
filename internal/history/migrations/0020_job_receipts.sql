-- A receipt and its job are committed in the same transaction, before launch.
CREATE TABLE job_receipts (
    workspace TEXT NOT NULL,
    request_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    job_id TEXT NOT NULL UNIQUE REFERENCES jobs(id),
    PRIMARY KEY (workspace, request_id)
) STRICT;
