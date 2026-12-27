-- Why the last fetch failed, in words. '' when it did not.
ALTER TABLE feed ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
