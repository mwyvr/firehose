-- Seconds between fetches that the feed itself asks for; 0 when it does not say.
ALTER TABLE feed ADD COLUMN asked_interval INTEGER NOT NULL DEFAULT 0;
