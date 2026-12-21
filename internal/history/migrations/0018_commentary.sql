-- JSON array of cumulative UTF-8 byte offsets within the unchanged assistant
-- message. NULL for legacy messages and replies without commentary.
ALTER TABLE messages ADD COLUMN commentary_ends TEXT;
