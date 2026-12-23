-- Split a feed's identity from its fetch target. url stays exactly as
-- configured (sync and the config joins match on it); canonical_url is where a
-- permanent redirect led, or '' when there is none.
ALTER TABLE feed ADD COLUMN canonical_url TEXT NOT NULL DEFAULT '';
