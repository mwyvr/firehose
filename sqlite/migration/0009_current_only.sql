-- From the config: the feed's items are its current state, and never too old.
ALTER TABLE feed ADD COLUMN current_only INTEGER NOT NULL DEFAULT 0;
