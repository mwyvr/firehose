package render

import (
	"net/url"
	"sort"
	"strings"

	"github.com/mwyvr/firehose"
)

// Cross-feed dedupe: the same story arriving via multiple feeds renders
// once per page. Identity is the canonical item URL (exact match after
// tracker-stripping), plus the entry when a feed links several to one page;
// items without a URL are never deduped.

// trackerParams are query parameters that identify the click, not the
// content. Matched case-insensitively; utm_* matches by prefix.
var trackerParams = map[string]bool{
	"cmp": true, "cmpid": true, "fbclid": true, "gclid": true,
	"igshid": true, "mc_cid": true, "mc_eid": true,
}

// canonicalItemURL normalizes an item URL: lowercased scheme and host,
// fragment dropped, tracker params removed, remaining query preserved in
// order. Trailing slashes and scheme are significant; unparseable input
// is returned as-is.
func canonicalItemURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	u.ForceQuery = false // a bare trailing "?" names the same page

	if u.RawQuery != "" {
		var kept []string
		for _, pair := range strings.Split(u.RawQuery, "&") {
			name := pair
			if i := strings.Index(pair, "="); i >= 0 {
				name = pair[:i]
			}
			name = strings.ToLower(name)
			if strings.HasPrefix(name, "utm_") || trackerParams[name] {
				continue
			}
			kept = append(kept, pair)
		}
		u.RawQuery = strings.Join(kept, "&")
	}
	return u.String()
}

// fragment returns the part of a URL after "#".
func fragment(raw string) string {
	_, frag, _ := strings.Cut(raw, "#")
	return frag
}

// entryOnPage tells apart entries that link to one page, as changelogs and
// podcasts do: by the fragment, else the title.
func entryOnPage(it *firehose.Item) string {
	if frag := fragment(it.URL); frag != "" {
		return "#" + frag
	}
	return strings.ToLower(strings.TrimSpace(it.Title))
}

// sharedPages returns the pages that a single feed links several entries to.
// The same entry again is a repost and doesn't count.
func sharedPages(items []*firehose.Item) map[string]bool {
	type page struct {
		feedID int64
		url    string
	}
	first := map[page]string{}
	shared := map[string]bool{}
	for _, it := range items {
		if it.URL == "" {
			continue
		}
		p := page{it.FeedID, canonicalItemURL(it.URL)}
		entry := entryOnPage(it)
		if seen, ok := first[p]; !ok {
			first[p] = entry
		} else if seen != entry {
			shared[p.url] = true
		}
	}
	return shared
}

// dedupeItems collapses duplicates in a newest-first slice. Winner per
// story: full content, then earliest published, then config feed
// order. Returns kept items in original order and, per kept item, the
// other source titles in config feed order.
func dedupeItems(items []*firehose.Item, meta map[int64]feedMeta, feedOrder map[int64]int) ([]*firehose.Item, map[*firehose.Item][]string) {
	shared := sharedPages(items)
	groups := map[string][]*firehose.Item{}
	for _, it := range items {
		if it.URL == "" {
			continue
		}
		key := canonicalItemURL(it.URL)
		if shared[key] {
			key += "\n" + entryOnPage(it)
		}
		groups[key] = append(groups[key], it)
	}

	winner := map[*firehose.Item]bool{}
	alsoVia := map[*firehose.Item][]string{}
	for _, group := range groups {
		if len(group) == 1 {
			winner[group[0]] = true
			continue
		}
		sort.SliceStable(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if a.FullContent != b.FullContent {
				return a.FullContent
			}
			if !a.Published.Equal(b.Published) {
				return a.Published.Before(b.Published)
			}
			return feedOrder[a.FeedID] < feedOrder[b.FeedID]
		})
		w := group[0]
		winner[w] = true

		seen := map[string]bool{meta[w.FeedID].title: true}
		others := group[1:]
		sort.SliceStable(others, func(i, j int) bool {
			return feedOrder[others[i].FeedID] < feedOrder[others[j].FeedID]
		})
		for _, o := range others {
			t := meta[o.FeedID].title
			if t != "" && !seen[t] {
				seen[t] = true
				alsoVia[w] = append(alsoVia[w], t)
			}
		}
	}

	kept := items[:0]
	for _, it := range items {
		if it.URL == "" || winner[it] {
			kept = append(kept, it)
		}
	}
	return kept, alsoVia
}
