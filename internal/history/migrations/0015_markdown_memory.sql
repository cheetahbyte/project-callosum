-- A live row with no SQL payload is backed by a managed Markdown file.
CREATE TABLE assistant_memory_new (
    id                TEXT PRIMARY KEY,
    assistant_id      TEXT NOT NULL REFERENCES assistants (id),
    responsibility_id TEXT REFERENCES assistant_responsibilities (id),
    text              TEXT,
    created_at        INTEGER NOT NULL,
    forgotten_at      INTEGER,
    CHECK (forgotten_at IS NULL OR text IS NULL)
) STRICT;

INSERT INTO assistant_memory_new SELECT * FROM assistant_memory;
DROP TABLE assistant_memory;
ALTER TABLE assistant_memory_new RENAME TO assistant_memory;
CREATE INDEX assistant_memory_by_assistant ON assistant_memory (assistant_id, created_at);

CREATE TABLE memory_root (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    path      TEXT NOT NULL,
    identity  TEXT NOT NULL
) STRICT;
