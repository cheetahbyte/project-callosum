-- A handoff starts a new conversation from an earlier one. Its first run is
-- sent a payload-free handoff record of that conversation, stored like a
-- follow-up's snapshot in context_snapshots so that a later continuation
-- sends the same record again. This names the earlier conversation; its
-- own records are never changed by a handoff.
ALTER TABLE conversations ADD COLUMN handoff_of TEXT REFERENCES conversations (id);
