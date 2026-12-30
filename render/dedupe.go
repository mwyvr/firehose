package render

import (
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/mwyvr/firehose"
)

// Merging duplicates: a story that several feeds carry shows once per page.
// Stories are the same if their links are, ignoring click tracking. Where one feed
// links several entries to a page, the entry must match too. Stories without a
// link are never merged.

// trackerParams are query parameters that track the click. utm_* counts too.
var trackerParams = map[string]bool{
	"cmp": true, "cmpid": true, "fbclid": true, "gclid": true,
	"igshid": true, "mc_cid": true, "mc_eid": true,
}

// canonicalItemURL is raw without what doesn't change the page it leads to: the
// fragment, tracking parameters, http instead of https, and the case of the host.
func canonicalItemURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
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

// pageOf names the page a story links to. A link without a host, as local files may
// have, means something only within its feed.
func pageOf(it *firehose.Item) string {
	page := canonicalItemURL(it.URL)
	if u, err := url.Parse(it.URL); err != nil || u.Host == "" {
		return strconv.FormatInt(it.FeedID, 10) + " " + page
	}
	return page
}

// fragment returns the part of a URL after "#".
func fragment(raw string) string {
	_, frag, _ := strings.Cut(raw, "#")
	return frag
}

// entryOnPage tells apart entries that link to one page, as changelogs and
// podcasts do, by the fragment or else the title.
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
		p := page{it.FeedID, pageOf(it)}
		entry := entryOnPage(it)
		if seen, ok := first[p]; !ok {
			first[p] = entry
		} else if seen != entry {
			shared[p.url] = true
		}
	}
	return shared
}

// dedupeItems merges duplicates in items, which are newest first. Of each story it
// keeps the copy with the full text, else the earliest, else the one whose feed
// comes first in the config. It also returns the titles of the other feeds that
// carried each story. It reuses the items slice.
func dedupeItems(items []*firehose.Item, meta map[int64]feedMeta, feedOrder map[int64]int) ([]*firehose.Item, map[*firehose.Item][]string) {
	shared := sharedPages(items)
	groups := map[string][]*firehose.Item{}
	for _, it := range items {
		if it.URL == "" {
			continue
		}
		key := pageOf(it)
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
