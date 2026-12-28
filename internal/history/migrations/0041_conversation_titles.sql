CREATE TABLE conversation_titles (
    conversation_id TEXT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
    title TEXT NOT NULL
) STRICT;
