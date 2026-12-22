-- Instructions and memory live in SOUL.md and MEMORY.md of the assistant's
-- private directory (spec 0070). An assistant from before that keeps its text
-- in assistant_profiles and assistant_memory until migrate-files moves it.
ALTER TABLE assistants ADD COLUMN files_ready INTEGER NOT NULL DEFAULT 0 CHECK (files_ready IN (0, 1));
