# CHANGE LOG

# UNRELEASED

- Atom feeds: `atom` publishes each page as a feed too, `index.xml` beside
  `index.html`, with titles, excerpts, or full stories. Set it overall, per page,
  or per feed; it needs `base_url`. Off by default. `atom_items` limits each to
  its newest 200 stories.
- `max_items` limits how many stories one feed may have on a page, overall or per
  feed. No limit by default.
- `display_window` works on a page too, and limits every feed on it.
- `docs/config.md` describes every option. The example feed from
  `firehose init` is regrouped.
- Pages: a heading for each day, the source and time in the margin on wide screens,
  shorter lines, more space between stories, and a clearer menu. Phones show only the
  title, source, time, and two lines of an excerpt.
- `dedupe` also merges copies of a syndicated story that each paper publishes at its
  own address, and keeps the feed listed first in the config.
- `dedupe` also drops a Google News copy of a story that another feed has.
- A story dated in the future, as from a wrong time zone, takes the time it was
  first seen. A day ahead was allowed before.
- "also via" names one feed and counts the rest; hover for all of them.
- "The post ... appeared first on ..." and authors named "none" are removed.
- `extras/ffind` searches the stored stories from the command line.
- `docs/deploy.md`: running the server targets without a sudo password.
- An option in the wrong section gets a warning that says where it belongs, and
  `check` ends with the number of warnings.
- Fixed: a keyword with spaces around it, such as `" ai "`, matches at the start
  of a story too, and keywords of only spaces are ignored.
- Fixed: `timezone` applies to every date without a zone, such as
  `2026-12-20 15:04`. Stories already stored keep their dates.
- Fixed: a full text of only a tracking pixel or script gives way to the
  description, and trackers sized `1px` or `01` are removed.
- Fixed: a story whose own link is unusable keeps the links and images in its
  text. Addresses with a stray `%`, such as `/100%-off`, work, and `#` images are
  removed.
- The health page counts failing and moved feeds, lists them first, and shortens
  long addresses; hover for the full one.
- Fixed: the health page says when a feed has no entries, even while its older
  stories still show.
- Fixed: a user name and password in a story's links or images are no longer
  published.
- Fixed: quotes after an interrupted sentence (`"I was--" he said`) and after a
  hyphen (`non-"native"`) face the right way, and `'90s` gets an apostrophe.
- Fixed: a story that feeds link to by both `http` and `https` shows once.
- Fixed: `check` compares categories exactly as pages do, which matters for some
  Greek and Turkish names.
- Fixed: when a feed lists a story twice, a dated copy beats an undated one, and at
  the same date the full text beats a teaser.
- Fixed: images embedded as `data:` no longer show as broken or hide the
  description, and blocks inside a figure no longer run together.
- Code blocks holding links or images, or over 100 KB, are not highlighted.
- Fixed: excerpts drop empty tables and paragraphs, and keep the words around an
  image apart. Chinese and Japanese are shortened, counting each character.
- Fixed: `firehose test` reports a date too far ahead as unusable, as a fetch does.
- Fixed: stories from different local files with the same relative link no longer
  merge.
- Fixed: plain text in JSON feeds, and in Atom content marked as text, keeps its
  line breaks and anything that looks like a tag, such as `<vector>`.
- `check` rejects page names that differ only in case from each other or from a
  file firehose writes, as `STYLE.CSS` does. A Mac treats them as one file.
- Fixed: stories without a GUID that share a link or a title no longer hide each
  other. Those with neither GUID nor link may show twice until the old copy expires.
- Fixed: an excerpt of very deeply nested HTML can't swallow the rest of the page,
  and a cut right after an ellipsis adds no second one.
- Fixed: a run started during another waits instead of failing with "database is
  locked".
- `check` rejects `rewrite_host` hosts that differ only in case.
- Fixed: stories with the same time, or no date, show in the order their feed lists
  them, not in reverse. Those already stored stay as they are.
- Fixed: a full text that `strip_selectors` empties gives way to the description,
  with no empty "Read more".
- Fixed: a feed's login is no longer sent over plain HTTP when its HTTPS address
  redirects there. Such a feed may now fail; give it a working HTTPS address.
- Fixed: changing a feed's settings no longer drops a stored story when the feed
  lists another with the same path on a different host.
- Fixed: a local feed that is a pipe fails instead of hanging the run, and
  `firehose test` survives a null entry in a JSON feed.
- Fixed: blank IDs and authors in JSON feeds count as missing, `#` is no longer
  taken as a story's image, and a quote right after an image faces the right way.
- `check` rejects categories with spaces around them, headers that differ only in
  case, and feed addresses without `https:`. An unknown section gets one warning.
- Fixed: JSON feeds larger than 4 KB were rejected as "not a feed".
- Fixed: an RSS story without a link uses its `guid`, if that is a web address.
- Fixed: formatting such as `<cite>` no longer shows in titles.
- Fixed: `headers` of your own, such as `X-Api-Key`, no longer go to another site
  after a redirect, as logins already didn't. `Accept`, `Accept-Language`, `Referer`,
  and `User-Agent` still do.
- Fixed: a feed that moved for good could miss its new address's stories until the
  next one.
- Fixed: `per_host_serial` covers redirects too.
- The first run fetches every feed in full once.

## v0.3.0:

**Upgrading**: run `firehose check` first; it rejects more bad configs than
before. The first run migrates the cache and fetches every feed in full once.

Features:

- The health page and `firehose test` say why a feed failed, not just "internal".
- The health page says why a working feed shows nothing, and marks a feed quiet
  when it has published nothing new.
- `fetch_every` spaces out fetches of one feed. A wait that a busy site asks for
  is obeyed, and the health page notes a feed that asks for longer gaps.
- `firehose -force FEED` retries one feed, named by part of its URL or title.
- Changed feed settings (filters, selectors, timezone, cache_retention) now apply
  to stories already stored.
- Podcast episodes and changelog entries that link to one page all show.
- `css_url = ""` loads no remote fonts; self-hosted fonts also switch them off.
- `firehose test` shows the redirects that led to a failure.
- Pages work in subdirectories; note_template accepts any URL scheme.
- `make vps` builds for any x86-64 or ARM server; `make deploy` stops if the new
  build rejects the server's config.

Privacy:

- User names and passwords in feed URLs stay out of pages, logs, errors, `test`,
  and `export`. An exported OPML file needs them re-entered.
- Login headers stay with the configured site after a redirect.

Stricter:

- `check` rejects invalid windows, timeouts, URLs, rewrite_host values, and
  categories; feeds no page shows; and outputs that leave output_dir or overwrite
  each other, the cache, or firehose's own files.
- `export`, `init`, and `version` reject extra arguments; `export -section`
  rejects an unknown section, and lists every feed for the all river.

Fetching:

- One bad date no longer stops every run. Undated stories keep their first-seen
  date, and dates over a day ahead count as undated.
- Feed timezones apply to every date without a zone.
- Feeds return to the configured address when a redirect target keeps failing.
- A failed cache write leaves the feed to be fetched again.
- The newest of several entries sharing a GUID is kept.
- Highlighting stops after 5 seconds per feed; the remaining code stays plain.
- Cloudflare blocks, which tend to pass, are retried within 2 hours, or after
  fetch_every if that is longer.
- A huge fetch.concurrency starts no more workers than there are feeds.
- per_host_serial ignores the case of host names.
- cache_db paths may contain `#`, `?`, and `%`.

Reading:

- Quotes curl the right way next to links, emphasis, ellipses, and each other.
- Code blocks keep their highlighting, text, and line breaks.
- Titles no longer show HTML entities; headings and div blocks no longer run into
  the text after them.
- Excerpts show an ellipsis only when cut and skip image-only summaries; blank full
  text falls back to the summary.
- Lead images also come from media:thumbnail, and skip blank, unsafe, or stripped
  ones. Tracking pixels are removed.
- Links and images with a space in the address are kept; stories with unusable
  links show as plain titles. Relative links resolve against the final address.
- Deeply nested entries keep only their text, so they can't break the page.
- Filters match text as the reader sees it; blank include keywords are ignored.
- strip_selectors work on top-level elements.
- Links that differ only by a trailing "?" are one story.
- Feed titles follow the feed once an override is removed; pages without a title
  use the output's name.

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
