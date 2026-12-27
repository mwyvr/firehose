-- Why the last fetch failed or brought nothing, in words. '' when all is well.
ALTER TABLE feed ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
