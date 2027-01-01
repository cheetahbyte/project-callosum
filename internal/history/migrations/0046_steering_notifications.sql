ALTER TABLE steering ADD COLUMN notification INTEGER NOT NULL DEFAULT 0 CHECK (notification IN (0, 1));
