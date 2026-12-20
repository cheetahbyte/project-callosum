-- Code Mode: a call made by a code script is its own operation, linked to
-- the code operation it ran under. Such an operation stands for no call of
-- the reply, and its result is never retained: the model was sent only what
-- the script printed, which is the code operation's result.
ALTER TABLE operations ADD COLUMN parent_id TEXT REFERENCES operations (id);
