# Configuration

`firehose init` writes a complete config with every option and its default.
`firehose check` validates yours and warns about misspelled options.

An option set on a feed wins over the same one on an output (a page), which wins
over `[settings]`. The most specific one wins even when it is the larger, so
`atom_items = 50` on a page beats `atom_items = 10` in `[settings]`. The exception
is a page's `display_window`, which also limits feeds that have a longer one.

Two limits are easily mixed up:

- `max_items` limits what comes in: how many stories one source feed may put on a
  page. Set it on a `[[feed]]`, or in `[settings]` for every feed.
- `atom_items` limits what goes out: how many stories a published Atom feed
  carries. Set it on an `[[output]]`, or in `[settings]` for every page.

Changes take effect at the next run. Changed filters on a feed that isn't due
yet wait for its next fetch.

## An example

```toml
[settings]
output_dir = "/var/www/firehose"
cache_db   = "/var/lib/firehose/cache.db"
base_url   = "https://news.example.org/"
body       = "excerpt"
atom       = "excerpt"
atom_items = 100

[[output]]
name       = "all"
file       = "index.html"
title      = "Everything"
categories = ["*"]

[[output]]
name       = "local"
file       = "local.html"
title      = "Local news"
categories = ["local"]
atom_items = 25                      # this page's Atom feed only

# A plain feed needs only this much.
[[feed]]
url        = "https://blog.example.org/feed.xml"
categories = ["tech"]

# A busy one, tamed.
[[feed]]
url         = "https://paper.example.net/rss"
title       = "The Paper"
categories  = ["local", "news"]
max_items   = 5
exclude     = ["horoscope", "sponsored"]
exclude_url = ["/sports/"]
fetch_every = "4h"

# A slow one, kept visible for longer.
[[feed]]
url            = "https://town.example.ca/notices.xml"
categories     = ["local"]
display_window = "720h"
body           = "full"
atom           = "none"              # on the page, but not in the Atom feeds
```

## `[settings]`

Only `output_dir` and `cache_db` are required.

| Option                 | Default         | What it does |
| ---------------------- | --------------- | ------------ |
| `output_dir`           |                 | Where the pages are written. |
| `cache_db`             |                 | The cache file. Safe to delete. Keep it outside `output_dir`, or it is published. |
| `display_window`       | `"336h"`        | How far back stories show: 14 days. |
| `cache_retention`      | `"720h"`        | How long stories are stored: 30 days. At least `display_window`. |
| `timezone`             | the system's    | An IANA name, for the dates shown and dates that come without a zone. |
| `body`                 | `"full"`        | `title`, `excerpt`, `full`, or `excerpt+expand`. |
| `excerpt_words`        | `60`            | Length of an excerpt. |
| `excerpt_image`        | `"none"`        | `lead` shows the first image with an excerpt. |
| `max_items`            | `0`             | Most stories one feed may have on a page. 0 is no limit. |
| `atom`                 | `"none"`        | What the pages' Atom feeds carry: `title`, `excerpt`, or `full`. `none` writes none. |
| `atom_items`           | `200`           | Most stories in each Atom feed. 0 is no limit. |
| `base_url`             |                 | The address `output_dir` is served at. Needed for `atom`. |
| `dedupe`               | `true`          | Shows a story that several feeds carry once, crediting the others. Of a syndicated story, such as a news agency's, the feed listed first in the config is kept. |
| `reading_time`         | `true`          | Shows "~3 min". |
| `links_new_tab`        | `false`         | Opens stories in a new tab. |
| `note_template`        |                 | Adds a "note" link to each story: an address with `{title}` and `{url}` in it. |
| `theme`                | `"auto"`        | `auto`, `light`, or `dark`. Readers can switch. |
| `typography`           | `true`          | Tidies quotes, dashes, and ellipses, except in code. |
| `highlight`            | `true`          | Colours code whose language is given. |
| `highlight_theme`      | `"github"`      | Its [chroma style](https://xyproto.github.io/splash/docs/), light. |
| `highlight_theme_dark` | `"github-dark"` | The same, dark. |

## `[fetch]`

| Option            | Default            | What it does |
| ----------------- | ------------------ | ------------ |
| `concurrency`     | `8`                | How many feeds are fetched at once. |
| `per_host_serial` | `true`             | Fetches feeds from the same host one at a time. |
| `timeout`         | `"20s"`            | How long one fetch may take. |
| `user_agent`      | `"firehose/1.0 (+https://github.com/mwyvr/firehose)"` | How firehose identifies itself. |
| `accept_language` | `"en"`             | The language it asks for. |

## `[fonts]`

| Option           | Default           | What it does |
| ---------------- | ----------------- | ------------ |
| `content_family` | `"Crimson Pro"`   | The font of stories. |
| `chrome_family`  | `"IBM Plex Sans"` | The font of everything else. |
| `css_url`        | Google Fonts      | The stylesheet that loads both. `""` loads none. Change it with the families. |
| `content_src`    |                   | A font file to host yourself, such as `"/fonts/CrimsonPro.woff2"`. Turns off the default `css_url`. |
| `chrome_src`     |                   | The same, for `chrome_family`. |

## `[[feed]]`

Only `url` is required.

| Option            | Example                       | What it does |
| ----------------- | ----------------------------- | ------------ |
| `url`             | `"https://example.org/feed"`  | The feed's address, or `file://` and a full path for a local file. Links in a local file must be full addresses. |
| `title`           | `"The Paper"`                 | Replaces the feed's own title. |
| `categories`      | `["local", "news"]`           | The sections it appears in. |
| `body`            | `"excerpt"`                   | `title`, `excerpt`, `full`, or `excerpt+expand`. |
| `excerpt_image`   | `"lead"`                      | `lead` shows the first image with an excerpt; `none` doesn't. |
| `display_window`  | `"720h"`                      | How long its stories show. At most `cache_retention`. |
| `current_only`    | `true`                        | Shows only what the feed lists now, whatever its age. See below. |
| `max_items`       | `5`                           | Most stories it may have on a page, and in that page's Atom feed. 0 is no limit. |
| `atom`            | `"excerpt"`                   | What the Atom feeds carry of it: `none`, `title`, `excerpt`, or `full`. Only pages that have an Atom feed. |
| `fields`          | `{ items = "events", ... }`   | Reads JSON that isn't a feed. See below. |
| `exclude`         | `["sponsored"]`               | Drops stories with any of these in the title or text. |
| `exclude_url`     | `["/sports/"]`                | Drops stories with any of these in the link. |
| `include`         | `["peace river"]`             | Keeps only stories that match an `include` or `include_url`. |
| `include_url`     | `["/west/"]`                  | The same, for the link. |
| `strip_selectors` | `["div.share"]`               | Removes these parts of each story, by CSS selector. |
| `timezone`        | `"America/Edmonton"`          | The zone of dates that come without one. |
| `rewrite_host`    | `{ "wrong.example" = "right.example" }` | Corrects the host in links and GUIDs, subdomains included. |
| `fetch_every`     | `"6h"`                        | Time between fetches, though a run up to 15 minutes early counts. By default, every run. |
| `user_agent`      | `"Mozilla/5.0 ..."`           | Replaces firehose's own, for sites that block it. |
| `headers`         | `{ "Accept-Language" = "fr" }` | Extra request headers. Any that may be private stay with the feed's own site after a redirect. |

Text matching ignores case and finds words inside others: `"ads"` also drops
"roads". Put spaces around a word, `" ads "`, to match only the whole word; that
misses it before punctuation, as in "ads,". Excludes win over includes.

### Feeds of what is going on now

Some feeds aren't news but a state: power outages, road closures, warnings in effect.
An entry that leaves the feed is over. With `current_only`, it leaves the page too.

```toml
[[feed]]
url          = "https://www.bchydro.com/rss/outages/northern.xml"
title        = "BC Hydro outages: North"
categories   = ["alerts"]
current_only = true
```

- `display_window` and `cache_retention` don't apply: a road closed for months still
  shows.
- An entry keeps the time it was first seen, even if the feed gives it a new one each
  time. It is known by its link and title; if either changes, it is a new entry.
- Its entries aren't merged as duplicates.
- While the feed can't be fetched, its last entries stay. The health page says so.

### JSON that isn't a feed

Many public data services answer in JSON. `fields` names the parts that make an entry:

```toml
# Closed roads in B.C.'s Peace region, each with a link to its place on a map.
[[feed]]
url          = "https://api.open511.gov.bc.ca/events?area_id=drivebc.ca/8&status=ACTIVE&format=json"
title        = "DriveBC: Peace"
categories   = ["alerts"]
current_only = true
include      = ["(closed)"]

[feed.fields]
items = "events"
id    = "id"
title = "{roads.0.from} ({roads.0.state})"
date  = "created"
text  = "description"
link  = [
  "https://www.openstreetmap.org/?mlat={geography.coordinates.1}&mlon={geography.coordinates.0}#map=12/{geography.coordinates.1}/{geography.coordinates.0}",
  "https://www.openstreetmap.org/?mlat={geography.coordinates.0.1}&mlon={geography.coordinates.0.0}#map=12/{geography.coordinates.0.1}/{geography.coordinates.0.0}",
]
```

| Field   | What it does |
| ------- | ------------ |
| `items` | Where the list of entries is. Leave it out if the document is the list. |
| `id`    | What identifies an entry. Without it, its link does, or its title and date. |
| `title` | Required. |
| `link`  | Values put into an address are escaped. |
| `date`  | In any common form, or as seconds or milliseconds since 1970. `timezone` applies if it has none. |
| `text`  | Plain or HTML. |

- A dot goes a level down, and a number picks from a list, starting at 0:
  `roads.0.name`.
- With braces, several fields and your own text make one value.
- In a list of patterns, the first with all its fields is used. Above, a point on the
  map has one pair of coordinates and a stretch of road a list of them.
- `include` and `exclude` match the finished title and text.
- With `current_only`, an entry is known by its `id`, if you name one.

Check it with `firehose test URL`, which uses the `fields` in your config. Anything more,
such as calculations or combining sources, is for a program of your own that writes a
feed for firehose to read.

### Keeping a feed to your region

A national or world feed can crowd out the local ones. `max_items` doesn't help, as it
keeps the newest from anywhere. Look at how the feed's titles name a place, with
`firehose test URL`, and filter on that.

```toml
# "2026-12-24 06:46:58 UTC: M2.72 244 km WNW of Port Hardy, BC"
[[feed]]
url            = "https://www.earthquakescanada.nrcan.gc.ca/cache/earthquakes/canada-en.atom"
title          = "Earthquakes: BC and Alberta"
categories     = ["alerts"]
include        = [", BC", ", AB"]           # the comma avoids matches inside words
exclude        = [": M0", ": M1", ": M-"]   # nothing under magnitude 2
display_window = "168h"                     # a week

# "M 4.5 - 289 km ESE of Attu Station, Alaska"
[[feed]]
url            = "https://earthquake.usgs.gov/earthquakes/feed/v1.0/summary/4.5_week.atom"
title          = "USGS: Canada and northwest US, 4.5+"
categories     = ["alerts"]
include        = ["Canada", "Washington", "Oregon"]
display_window = "168h"
```

A keyword that never matches hides everything without an error. The health page then
says "no entries kept" and how many were filtered out.

## `[[output]]`

Each output is a page. `name` and `file` are required.

| Option          | Example           | What it does |
| --------------- | ----------------- | ------------ |
| `name`          | `"local"`         | Its identifier, as in `firehose export -section local`. |
| `file`          | `"local.html"`    | The file to write, inside `output_dir`. |
| `title`         | `"Local news"`    | Its heading and menu entry. By default, `name`. |
| `categories`    | `["local"]`       | Which feeds it shows. `["*"]`, or none, shows all. |
| `body`          | `"excerpt"`       | As for a feed. |
| `excerpt_image` | `"lead"`          | As for a feed. |
| `reading_time`  | `false`           | Shows or hides "~3 min". |
| `atom`          | `"full"`          | What this page's Atom feed carries. `none` writes no feed. |
| `atom_items`    | `25`              | Most stories in its Atom feed. 0 is no limit. |
| `display_window` | `"72h"`          | How far back it goes, and its Atom feed. A feed's own applies only if shorter. At most `cache_retention`. |
