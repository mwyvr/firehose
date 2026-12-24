-- Entries without a date keep their first-seen time for as long as the feed
-- lists them. Rows stored before this are flagged when next fetched.
ALTER TABLE item ADD COLUMN undated INTEGER NOT NULL DEFAULT 0;
