ALTER TABLE queued_messages ADD COLUMN notification INTEGER NOT NULL DEFAULT 0 CHECK (notification IN (0, 1));
