-- A custom look replaces its preset; existing preset rows need no backfill.
ALTER TABLE assistant_avatars ADD COLUMN custom_definition TEXT
    CHECK ((shape = 'custom') = (custom_definition IS NOT NULL));
