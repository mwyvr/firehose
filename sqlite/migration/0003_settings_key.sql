-- Which settings the stored items were produced with. '' (every row on upgrade)
-- never matches, so each feed is fetched in full once.
ALTER TABLE feed ADD COLUMN settings_key TEXT NOT NULL DEFAULT '';
