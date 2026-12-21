-- An assistant's chosen avatar look; clients derive a default when absent.
CREATE TABLE assistant_avatars (
    assistant_id TEXT PRIMARY KEY NOT NULL REFERENCES assistants (id),
    shape TEXT NOT NULL,
    material TEXT NOT NULL,
    color TEXT NOT NULL
) STRICT;
