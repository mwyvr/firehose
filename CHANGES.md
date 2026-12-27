# UNRELEASED

- Code blocks keep their highlighting when the language is one class of several.
- A user name and password in a feed URL, even a mistyped one, are no longer published or logged.
- check catches two outputs that write the same file under different spellings.
- Links that differ only by a trailing "?" are treated as the same story.
- export -section reports an unknown section.
- The generated config shows the per-output overrides.
- export -section with the all river's name lists every feed.
- Changelog entries and podcast episodes that link to one page are separate stories.
- The health page marks a feed quiet when it has published nothing new.
- Excerpts skip image-only summaries, leave no empty paragraphs, and show an ellipsis only when cut.
- Custom note_template schemes work, as do pages in subdirectories.
- check rejects output files outside output_dir, or that would overwrite cache_db.
- Stories with unusable links show as plain titles.
- export, init, and version reject extra arguments; help lists the test -tz flag.
- export -h and test -h no longer exit with an error.
- per_host_serial ignores the case of host names.
- Pages without a title use the output's name.
- firehose test and export hide the user name and password in a feed URL.
- check rejects rewrite_host values that are not hostnames, and blank categories.
- Blank include keywords are ignored.
- The health page and firehose test say why a feed failed, not just "internal".
- The health page also says why a working feed shows nothing.
- firehose test shows the redirects that led to a failure.
- css_url = "" loads no remote fonts.

fix: one bad feed date no longer stops every run

- Undated stories keep their first-seen date.
- Dates more than a day ahead count as undated, so they no longer stick to the top.
- Login headers stay with the configured site after a redirect.
- Feeds fall back to the configured address when a redirect target keeps failing.
- Feed timezones apply to every date without a zone.
- Stalled downloads are reported as timeouts, not parse errors.
- Filters match text as the reader sees it, across formatting and curly quotes.
- Nested quotes, and quotes next to links, emphasis, and ellipses, curl the right way.
- Highlighted code blocks keep all their text and line breaks.
- strip_selectors work on top-level elements; tracking pixels are removed.
- media:thumbnail images are used as lead images.
- Lead images skip blank and unusable addresses, and any that strip_selectors removed.
- Titles no longer show HTML entities.
- Blank full text falls back to the summary.
- Headings and div blocks no longer run into the text after them.
- Links and images with a space in the address are kept.
- Entries nested too deeply keep only their text, so they can't break the page.
- When entries share a GUID, the newest is kept.
- Raising cache_retention brings back older entries the feed still lists.
- Highlighting stops after 5 seconds per feed; the remaining code stays plain.

Note: the cache is migrated and every feed refetched once on the first run.

fix: changed feed settings now apply to stories already stored

- Refetch feeds when stored-item settings change, replacing stored items.
- Stories the feed no longer lists stay, unless the new filters reject them.
- Failed cache writes leave the feed unchanged.
- Relative links and lead images resolve against the final address.
- Feed titles follow the feed unless overridden; a removed override no longer sticks.
- `check` rejects invalid windows, timeouts, URLs, unshown feeds, and reserved outputs.
- Self-hosted fonts switch off the default stylesheet.

## v0.2.7:

fix: feeds that permanently redirect keep their cache

- Moved feeds no longer deleted and refetched every run. Health
  page shows the new address; history is retained even after updating config.
- Listing both a feed's old and new address no longer fails the run.
- Relative item links resolve against the feed, not the firehose host.
- rewrite_host: the most specific matching rule wins.
- check rejects trailing arguments instead of ignoring them.
- test: error previews no longer cut a character in half; relative links
  are shown resolved.

Note: cache rebuilds on first run after update.

## v0.2.6:

govulncheck: GO-2026-6860, upgrade golang.org/x/net to v0.62.0,
addresses a parsing performance issue related to stray end tags.

## v0.2.5:

fix: relative fixture dates — pipeline tests no longer expire

Fixtures carried hardcoded July 2026 pubDates. Past 30 days of
cache_retention every item is dropped at the retention gate, so all
eight pipeline tests began asserting against empty upserts. Not a kid v2
problem: no sqlite test failed, and kid is used only there.

Fixtures now derive dates from time.Now() via two helpers in
feed_test.go: zonedAgo (RFC1123Z, explicit offset) and looseAgo
(zoneless rescue layout, UTC). Relative offsets preserve the original
item ordering where tests depend on it.

modified: feed/feed_test.go — zonedAgo/looseAgo/rssBody helpers;
rssTemplate takes the date; call sites
modified: feed/dates_test.go — govstack end-to-end uses a fresh
rescued date and derives its expected
value from the same string
modified: feed/filters_test.go — relative stamps; the timezone test
derives fixture and expectation from
one instant, so the offset assertion
stays real (and DST-correct) year-round
modified: feed/local_test.go — template filled at use
modified: feed/rewrite_test.go — relative stamp

Deliberately unchanged: the 2022 and 2020 fixtures (they exist to be
dropped by retention) and the parse-tier tables (no storage, no clock).

Applies on top of your local kid v2 bump; test files only.

## Earlier:

- v0.2.3, 2026-07-15: improve filters and cleanup
- v0.2.2, 2026-07-14: Add per-feed source url hostname rewrite
- v0.2.1, 2026-07-13: Fix a miss: make categories case-insensitive
- v0.2.0, 2026-07-13: Cross-feed dedupe with "also via" attribution; per-feed `display_window`
- v0.1.0, 2026-07-12: Eat my own dog food initial beta release.
