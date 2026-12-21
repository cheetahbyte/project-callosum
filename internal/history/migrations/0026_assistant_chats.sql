-- A standalone chat belongs to one assistant, independent of project memberships.
CREATE TABLE assistant_chats (
    assistant_id TEXT PRIMARY KEY REFERENCES assistants (id),
    conversation_id TEXT NOT NULL UNIQUE REFERENCES conversations (id)
) STRICT;
