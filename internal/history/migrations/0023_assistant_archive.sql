-- Removing an assistant retires its identity without breaking history links.
ALTER TABLE assistants ADD COLUMN archived_at INTEGER;
