-- Current assistant settings, separate from run history. The profile belongs
-- to the stable identity, not to a workspace or to the assistant's name.
CREATE TABLE assistant_profiles (
    assistant_id TEXT PRIMARY KEY REFERENCES assistants (id),
    instructions TEXT NOT NULL,
    skills TEXT NOT NULL CHECK (json_valid(skills) AND json_type(skills) = 'array')
) STRICT;
