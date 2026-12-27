-- A date more than a day ahead now counts as none. Entries stored with one
-- would head the river until it passed, so they take the time last fetched.
UPDATE item SET published = fetched_at, undated = 1
WHERE julianday(substr(published, 1, 19)) > julianday(substr(fetched_at, 1, 19)) + 1;
