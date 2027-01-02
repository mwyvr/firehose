![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/mwyvr/firehose) [![ci](https://github.com/mwyvr/firehose/actions/workflows/ci.yml/badge.svg)](https://github.com/mwyvr/firehose/actions/workflows/ci.yml) [![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT) [![codecov](https://codecov.io/gh/mwyvr/firehose/branch/main/graph/badge.svg)](https://codecov.io/gh/mwyvr/firehose)

# firehose

<!--toc:start-->

- [firehose](#firehose)
  - [Features](#features)
  - [Install](#install)
  - [Examples](#examples)
  - [Quick start](#quick-start)
  - [Deployment](#deployment)
  - [Atom feeds](#atom-feeds)
  - [Future](#future)
  - [License](#license)

<!--toc:end-->

`firehose` is an RSS/Atom feed aggregator and static HTML generator that renders
your chosen feeds as a reverse-chronological _river of news_: one page for
everything, plus a page for each section you define, linked by a simple menu.
Inbound feed content is sanitized for safety, typography is normalized, and the
layout and styling are kept deliberately simple to favour reading on small and
larger devices alike.

`firehose` runs as a batch job — fetch, render, write, exit — typically from
a systemd timer or cron. Nothing stays resident and nothing listens on a port.
Deploy locally or remote using the web infrastructure you already have.

Why the name? Think _drinking from a fire hose_.

## Features

- **Sections**: sort feeds into categories, and give each section its own page
  and menu entry. A feed can appear in several.
- **One story, once**: the same story from several feeds shows once, with the
  others credited as "also via".
- **As much as you want to read**: titles, excerpts, full text, or excerpts that
  expand in place, set overall, per section, or per feed.
- **Atom feeds**: follow any page, or everything, in a feed reader. Send titles,
  excerpts, or full stories, set overall, per page, or per feed. Off by default.
- **Filters**: keep or drop stories by keyword or link, limit how many a busy feed
  may show, and strip unwanted page elements from a feed.
- **Easy on the eyes**: light and dark themes, reading times, highlighted code,
  and a "you were here" marker for what's new since your last visit. Pages work
  without JavaScript.
- **Polite fetching**: conditional requests, one connection per host at a time,
  an optional interval per feed, and
  back-off when a feed fails or its site asks.
- **Feed health**: an unlinked page, `firehose.html`, shows which feeds are
  failing and why, quiet, or have moved.

## Install

`firehose` is deliberately not dependent on `cgo` and thus is
portable across operating systems and architectures. The [releases page](https://github.com/mwyvr/firehose/releases) contains pre-built static
binaries for amd64/arm64 architecture macOS and Linux distributions.

Or, build it yourself:

```
go install github.com/mwyvr/firehose/cmd/firehose@latest
```

## Examples

![Example 1](docs/firehose1.png) ![Example 2](docs/firehose2.png)

## Quick start

```
firehose init > config.toml     # every option, annotated, at its default
$EDITOR config.toml             # add feeds and sections; set output_dir, cache_db
firehose -config config.toml check
firehose -config config.toml    # generate
```

[docs/config.md](docs/config.md) describes every option, with an
example.

**Usage**:

```
firehose               generate: fetch, cache, render, write (default)
firehose -force        generate, ignoring backoff and fetch_every
firehose -force FEED   the same for one feed: part of its URL or title
firehose check         validate config + dry-run templates (no network)
firehose test URL      diagnose one feed, verbose (-ua, -tz, -H "K: V")
firehose export        feed list as OPML to stdout (-section NAME)
firehose init          annotated default config to stdout
firehose version       print the version
```

**Try it locally**:

```
make dev                    # builds, fetches sample feeds into ./build/dev, renders
open build/dev/index.html   # build/dev/firehose.html = health page
```

## Deployment

`firehose` generates static HTML to serve up via the local or remote web
server infrastructure you already have in place. See examples and more in
[docs/deploy.md](docs/deploy.md).

## Atom feeds

```toml
[settings]
base_url = "https://news.example.org/"  # where output_dir is served
atom     = "excerpt"                    # none | title | excerpt | full
```

Each page then has a feed beside it: `index.xml` for `index.html`. Set `atom` on
an `[[output]]` or a `[[feed]]` to override it there; `"none"` on a feed leaves
its stories out. Each carries its newest 200 stories; change that with
`atom_items`, overall or per page.

`full` republishes other people's stories whole. On a public site, `excerpt` is
kinder to their authors. Turning `atom` off does not delete feeds already written.

## Future

Not a lot planned. Possibly:

- OPML import (`firehose export` already writes OPML)
- Feeds from other JSON or XML sources, by naming the fields that hold the title,
  link, date, and text.
- _Maybe_ user-definable templates and CSS overrides.

## License

MIT — see [LICENSE](LICENSE).
