-- What a desktop operation did, such as click or screenshot (spec 0076): one
-- of a fixed set of names, never an argument. NULL for every other tool and
-- for operations recorded before this version.
ALTER TABLE operations ADD COLUMN action TEXT;
