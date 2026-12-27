package feed

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"
	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"

	"github.com/mwyvr/firehose"
)

// convert maps parsed entries to storable items. base is the address the
// document came from; relative links resolve against it. Entries older than the
// retention cutoff, without any dedupe identity, or rejected by the feed's
// keyword filters produce nothing; one bad entry never affects its
// neighbors. Of entries sharing a GUID, the newest is kept.
func (f *Fetcher) convert(fd *firehose.Feed, base string, parsed *gofeed.Feed, now time.Time, strip []cascadia.SelectorGroup) []*firehose.Item {
	loc := feedLocation(fd.Timezone)
	cutoff := now.Add(-f.cfg.Settings.CacheRetention.D())
	items := make([]*firehose.Item, 0, len(parsed.Items))
	byGUID := make(map[string]int, len(parsed.Items))
	budget := highlightBudget
	for _, entry := range parsed.Items {
		if entry == nil {
			continue
		}
		item := f.itemFromEntry(fd, base, entry, now, cutoff, strip, loc, &budget)
		if item == nil {
			continue
		}
		if i, dup := byGUID[item.GUID]; dup {
			if item.Published.After(items[i].Published) {
				items[i] = item
			}
			continue
		}
		byGUID[item.GUID] = len(items)
		items = append(items, item)
	}
	return items
}

// itemFromEntry converts one entry, or returns nil to skip it. The content
// pipeline order:
//
//	select body -> sanitize -> typography -> highlight -> filters
//
// Sanitize must run first (everything downstream assumes clean, absolutized
// HTML); typography and highlight both refuse to touch code, which only
// works on a parsed-and-normalized tree; filters match against the final
// text a reader would see.
func (f *Fetcher) itemFromEntry(fd *firehose.Feed, feedURL string, entry *gofeed.Item, now, cutoff time.Time, strip []cascadia.SelectorGroup, loc *time.Location, budget *time.Duration) *firehose.Item {
	published, undated := publishedTime(entry, now, loc)
	if published.Before(cutoff) {
		return nil // would be purged immediately; skip the work
	}
	guid := entryGUID(entry)
	if guid == "" {
		return nil // nothing to dedupe on; unusable entry
	}

	raw, summaryRaw, fullContent := selectBody(entry)
	link := firehose.RewriteHost(absoluteLink(entry.Link, feedURL), fd.RewriteHost)
	if !followable(link) {
		link = ""
	}
	base := link
	if base == "" {
		base = feedURL
	}
	clean, summary, words := f.renderVoice(raw, summaryRaw, base, strip, budget)
	title := plainTitle(entry.Title)

	if skipByFilters(fd, title, clean, summary, link) {
		return nil
	}

	return &firehose.Item{
		FeedID: fd.ID,
		GUID:   firehose.RewriteHost(guid, fd.RewriteHost),
		Title:  title,
		// may be empty: linkless-title rule at render
		URL:         link,
		Author:      entryAuthor(entry),
		Published:   published.UTC(),
		BodyHTML:    clean,
		SummaryHTML: summary,
		LeadImage:   leadImage(entry, clean, summary, base),
		FullContent: fullContent,
		WordCount:   words,
		FetchedAt:   now.UTC(),
		Undated:     undated,
	}
}

// plainTitle decodes the entities left in a title that a feed wrote as HTML.
func plainTitle(title string) string { return html.UnescapeString(title) }

// followable reports whether html/template will publish link as it is; it
// blanks other schemes, leaving a dead title link.
func followable(link string) bool { return relativeOr(link, "http", "https", "mailto") }

// relativeOr reports whether link is relative or has one of schemes.
func relativeOr(link string, schemes ...string) bool {
	scheme, _, found := strings.Cut(link, ":")
	return !found || strings.Contains(scheme, "/") || slices.Contains(schemes, strings.ToLower(scheme))
}

// absoluteLink resolves a relative link against base; left alone it would
// point at the site firehose publishes to. Absolute and
// unparseable links, and links in local feeds, pass through.
func absoluteLink(link, baseURL string) string {
	u, err := url.Parse(link)
	if link == "" || err != nil || u.IsAbs() {
		return link
	}
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" {
		return link
	}
	return base.ResolveReference(u).String()
}

// selectBody applies the body precedence: content:encoded (full) over
// description (teaser). When both exist the description is kept separately
// as the summary — the excerpt engine prefers a feed-provided summary over
// truncating the full body.
func selectBody(entry *gofeed.Item) (raw, summaryRaw string, fullContent bool) {
	raw = entry.Content
	fullContent = !blankHTML(raw) // some feeds send an empty shell
	if !fullContent {
		raw = entry.Description
	} else {
		summaryRaw = entry.Description
	}
	return raw, summaryRaw, fullContent
}

// blankHTML reports whether a fragment has neither text nor an image.
func blankHTML(fragment string) bool {
	return strings.TrimSpace(textContent(fragment)) == "" && firstImgSrc(fragment) == ""
}

// renderVoice runs the one-voice content pipeline over a body and its
// optional summary: sanitize (strip selectors, absolutize, structural
// policy), then typography normalization, then declared-language
// highlighting. Word count is measured on the sanitized body.
func (f *Fetcher) renderVoice(raw, summaryRaw, base string, strip []cascadia.SelectorGroup, budget *time.Duration) (clean, summary string, words int) {
	clean, words = sanitize(raw, base, strip)
	if summaryRaw != "" {
		summary, _ = sanitize(summaryRaw, base, strip)
	}
	if f.cfg.Settings.Typography {
		clean = normalizeTypography(clean)
		if summary != "" {
			summary = normalizeTypography(summary)
		}
	}
	if f.cfg.Settings.Highlight {
		clean = highlight(clean, budget)
	}
	return clean, summary, words
}

// publishedTime prefers the published stamp, falls back to updated, and
// finally to the fetch time (an undated item is treated as new).
func publishedTime(entry *gofeed.Item, now time.Time, loc *time.Location) (published time.Time, undated bool) {
	// A year past 9999 (an offset can push 9999-12-31 there) cannot be read
	// back from the cache, and one well ahead would head the river until then,
	// so such dates count as no date. A day allows for clocks and time zones.
	if t, tier := resolvePublished(entry, loc); tier != DateNone && !t.After(now.Add(24*time.Hour)) {
		return t, false
	}
	return now, true
}

// entryGUID derives the dedupe identity: guid, then link, then title.
func entryGUID(entry *gofeed.Item) string {
	if entry.GUID != "" {
		return entry.GUID
	}
	if entry.Link != "" {
		return entry.Link
	}
	return entry.Title
}

// leadImage finds the item's representative image: first image in the
// sanitized body, else an image enclosure, else the entry's own image, else the
// first in the summary. Those outside the body are held to its rule: http, https, or relative.
func leadImage(entry *gofeed.Item, clean, summary, base string) string {
	if lead := firstImgSrc(clean); lead != "" {
		return lead
	}
	var candidates []string
	for _, enc := range entry.Enclosures {
		if enc != nil && strings.HasPrefix(strings.ToLower(enc.Type), "image/") {
			candidates = append(candidates, enc.URL)
		}
	}
	for _, thumb := range entry.Extensions["media"]["thumbnail"] {
		candidates = append(candidates, thumb.Attrs["url"])
	}
	if entry.Image != nil {
		candidates = append(candidates, entry.Image.URL)
	}
	candidates = append(candidates, firstImgSrc(summary))
	for _, c := range candidates {
		if u := absoluteLink(strings.TrimSpace(c), base); u != "" && relativeOr(u, "http", "https") {
			return u
		}
	}
	return ""
}

func entryAuthor(entry *gofeed.Item) string {
	if len(entry.Authors) > 0 && entry.Authors[0] != nil {
		return entry.Authors[0].Name
	}
	return ""
}
