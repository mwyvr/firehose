package feed

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/andybalholm/cascadia"
	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"

	"github.com/mwyvr/firehose"
)

// convert turns a document's entries into items and counts those it skips, by
// reason. base is the document's address, for relative links. Of entries sharing a
// GUID, the best copy stays.
func (f *Fetcher) convert(fd *firehose.Feed, base string, parsed *gofeed.Feed, now time.Time, strip []cascadia.SelectorGroup) ([]*firehose.Item, map[skip]int) {
	loc := feedLocation(fd.Timezone)
	cutoff := now.Add(-f.cfg.Settings.CacheRetention.D())
	if fd.CurrentOnly {
		cutoff = time.Time{}
	}
	items := make([]*firehose.Item, 0, len(parsed.Items))
	byGUID := make(map[string]int, len(parsed.Items))
	budget := highlightBudget
	skipped := map[skip]int{}
	ids := entryIDs(parsed)
	for i, entry := range parsed.Items {
		if entry == nil {
			continue
		}
		item, why := f.itemFromEntry(fd, base, entry, ids[i], now, cutoff, strip, loc, &budget)
		if item == nil {
			skipped[why]++
			continue
		}
		if fd.CurrentOnly && (fd.Fields == nil || len(fd.Fields.ID) == 0) {
			item.GUID = stateID(item, byGUID)
		}
		if i, dup := byGUID[item.GUID]; dup {
			if betterCopy(item, items[i]) {
				items[i] = item
			}
			continue
		}
		byGUID[item.GUID] = len(items)
		items = append(items, item)
	}
	return items, skipped
}

// stateID identifies an entry of a current_only feed by its link and title. Such
// feeds may give every entry a new GUID each time, or several the same one.
func stateID(item *firehose.Item, taken map[string]int) string {
	id := strings.TrimSpace(item.URL + " " + item.Title)
	for n, base := 2, id; ; n++ {
		if _, ok := taken[id]; !ok {
			return id
		}
		id = fmt.Sprintf("%s #%d", base, n)
	}
}

// betterCopy reports whether a should replace b, a copy of the same entry: a real
// date beats none, then the newer wins, then the full text.
func betterCopy(a, b *firehose.Item) bool {
	if a.Undated != b.Undated {
		return b.Undated
	}
	if !a.Published.Equal(b.Published) {
		return a.Published.After(b.Published)
	}
	return a.FullContent && !b.FullContent
}

// skip is why an entry was not kept.
type skip int

const (
	skipOld skip = iota
	skipFiltered
	skipUnusable
)

// NoEntries is the reason recorded for a feed that loads but lists nothing.
const NoEntries = "the feed has no entries"

// nothingKept says why none of a document's entries was kept.
func nothingKept(total int, skipped map[skip]int) string {
	if total == 0 {
		return NoEntries
	}
	var why []string
	for _, s := range []struct {
		kind skip
		text string
	}{{skipFiltered, "filtered out"}, {skipOld, "older than cache_retention"}, {skipUnusable, "without a title or link"}} {
		if n := skipped[s.kind]; n > 0 {
			why = append(why, fmt.Sprintf("%d %s", n, s.text))
		}
	}
	return "no entries kept: " + strings.Join(why, ", ")
}

// itemFromEntry converts one entry, or returns nil and why it is skipped.
// Filters come last, so they match the text a reader would see.
func (f *Fetcher) itemFromEntry(fd *firehose.Feed, feedURL string, entry *gofeed.Item, guid string, now, cutoff time.Time, strip []cascadia.SelectorGroup, loc *time.Location, budget *time.Duration) (*firehose.Item, skip) {
	published, undated := publishedTime(entry, now, loc)
	if published.Before(cutoff) {
		return nil, skipOld // it would be purged right away
	}
	if guid == "" {
		return nil, skipUnusable // nothing to know it by
	}

	raw, summaryRaw, fullContent := selectBody(entry)
	link, base := itemLink(entry.Link, feedURL, fd.RewriteHost)
	if !followable(link) {
		link = ""
	}
	clean, summary, words := f.renderVoice(raw, summaryRaw, base, strip, budget)
	if fullContent && blankHTML(clean) { // strip_selectors took it all
		fullContent = false
		clean, summary, words = f.renderVoice(summaryRaw, "", base, strip, budget)
	}
	title := plainTitle(entry.Title)

	if skipByFilters(fd, title, clean, summary, link) {
		return nil, skipFiltered
	}

	return &firehose.Item{
		FeedID:      fd.ID,
		GUID:        firehose.RewriteHost(guid, fd.RewriteHost),
		Title:       title,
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
	}, 0
}

// titleTags match text formatting around part of a title. A lone tag may be what the
// title is about, and 10<sup>2</sup> isn't 102.
var titleTags = func() (res []*regexp.Regexp) {
	for _, tag := range []string{"em", "i", "strong", "b", "cite", "span", "u", "small", "sub"} {
		res = append(res, regexp.MustCompile(`(?is)<`+tag+`(?:\s[^<>]*)?>(.*?)</`+tag+`\s*>`))
	}
	return res
}()

// plainTitle decodes the entities and removes the formatting left in a title that a
// feed wrote as HTML.
func plainTitle(title string) string {
	title = html.UnescapeString(title)
	if !strings.Contains(title, "</") {
		return title
	}
	for _, re := range titleTags {
		title = re.ReplaceAllString(title, "$1")
	}
	return title
}

// followable reports whether html/template will publish link as it is; it
// blanks other schemes, leaving a dead title link.
func followable(link string) bool { return relativeOr(link, "http", "https", "mailto") }

// relativeOr reports whether link is relative or has one of schemes.
func relativeOr(link string, schemes ...string) bool {
	scheme, _, found := strings.Cut(link, ":")
	return !found || strings.Contains(scheme, "/") || slices.Contains(schemes, strings.ToLower(scheme))
}

// itemLink returns an entry's link, and the base for the relative addresses in
// its text: the link if it is a web address, else the feed's address.
func itemLink(raw, feedURL string, rewrite map[string]string) (link, base string) {
	link = firehose.RewriteHost(absoluteLink(raw, feedURL), rewrite)
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return link, feedURL
	}
	return link, link
}

var percent = regexp.MustCompile(`%([0-9A-Fa-f]{2})?`)

// escapePercent escapes each bare "%" in an address that is invalid without it,
// such as /100%-off. Browsers accept those.
func escapePercent(raw string) string {
	if _, err := url.Parse(raw); err == nil {
		return raw
	}
	return percent.ReplaceAllStringFunc(raw, func(m string) string {
		if m == "%" {
			return "%25"
		}
		return m
	})
}

// absoluteLink resolves a relative link against base, or it would point into
// firehose's own site, and drops any login from it. Links in local feeds stay
// relative.
func absoluteLink(link, baseURL string) string {
	link = escapePercent(link)
	u, err := url.Parse(link)
	if link == "" || err != nil {
		return link
	}
	if u.User != nil {
		u.User = nil
		link = u.String()
	}
	base, err := url.Parse(baseURL)
	if u.IsAbs() || err != nil || base.Host == "" {
		return link
	}
	return base.ResolveReference(u).String()
}

// selectBody returns the full text if the feed sent it, with the description as
// its summary; otherwise the description is the body.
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

// blankHTML reports whether a fragment would leave a reader nothing to see: no
// text, and no image but trackers.
func blankHTML(fragment string) bool {
	nodes, err := parseFragment(fragment)
	if err != nil {
		return false // nested too deeply; sanitize keeps its text
	}
	root := underRoot(nodes)
	dropEmptyImages(root)
	return !hasContent(root)
}

// renderVoice cleans a body and its summary for publishing and counts the body's
// words. Cleaning comes first: the later steps rely on tidy HTML.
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

// publishedTime is the entry's date, or now if it has none that is usable.
func publishedTime(entry *gofeed.Item, now time.Time, loc *time.Location) (published time.Time, undated bool) {
	if t, tier := usableDate(entry, now, loc); tier != DateNone {
		return t, false
	}
	return now, true
}

// maxAhead is how far a publisher's clock may be ahead of ours.
const maxAhead = 10 * time.Minute

// usableDate is resolvePublished, with a date in the future as DateNone.
func usableDate(entry *gofeed.Item, now time.Time, loc *time.Location) (time.Time, string) {
	// A year past 9999 (an offset can push 9999-12-31 there) cannot be read
	// back from the cache, and one ahead, as from a wrong time zone, would head the
	// river until then, so such dates count as no date.
	t, tier := resolvePublished(entry, loc)
	if t.After(now.Add(maxAhead)) {
		return time.Time{}, DateNone
	}
	return t, tier
}

// entryIDs returns what identifies each of a document's entries: its GUID, else its
// link, else its title and date. A link that isn't the entry's own, being the
// site's or another entry's too, needs the title as well.
func entryIDs(parsed *gofeed.Feed) []string {
	titles := map[string]string{} // link -> title of the first entry with it
	shared := map[string]bool{parsed.Link: true}
	for _, entry := range parsed.Items {
		if entry == nil || strings.TrimSpace(entry.GUID) != "" {
			continue
		}
		if title, ok := titles[entry.Link]; !ok {
			titles[entry.Link] = entry.Title
		} else if title != entry.Title {
			shared[entry.Link] = true
		}
	}
	ids := make([]string, len(parsed.Items))
	for i, entry := range parsed.Items {
		switch {
		case entry == nil:
		case strings.TrimSpace(entry.GUID) != "":
			ids[i] = entry.GUID
		case entry.Link == "" && entry.Title != "":
			ids[i] = strings.TrimSpace(entry.Title + " " + rawDate(entry))
		case shared[entry.Link] && entry.Title != "":
			ids[i] = entry.Link + "#" + url.PathEscape(entry.Title)
		default:
			ids[i] = entry.Link
		}
	}
	return ids
}

// leadImage is the story's image: the first in the body, else an attached one, else
// the first in the summary.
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
		c = strings.TrimSpace(c)
		if strings.HasPrefix(c, "#") {
			continue
		}
		if u := absoluteLink(c, base); u != "" && relativeOr(u, "http", "https") {
			return u
		}
	}
	return ""
}

func entryAuthor(entry *gofeed.Item) string {
	if len(entry.Authors) > 0 && entry.Authors[0] != nil {
		// Some sites fill in "none".
		if name := strings.TrimSpace(entry.Authors[0].Name); !strings.EqualFold(name, "none") {
			return name
		}
	}
	return ""
}
