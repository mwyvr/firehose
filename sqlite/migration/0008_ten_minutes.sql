-- A date more than ten minutes ahead now counts as none; it was a day. See 0005.
UPDATE item SET published = fetched_at, undated = 1
WHERE julianday(substr(published, 1, 19)) > julianday(substr(fetched_at, 1, 19)) + 10.0 / 1440;
