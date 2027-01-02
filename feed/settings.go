package feed

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

// Items are stored finished: filtered, cleaned, and dated by the settings of that
// time. When any of those settings change, the feed is fetched in full and its items
// replaced. Stories it no longer lists stay as they are, unless the new filters
// drop them. Settings that only matter to rendering don't belong here.

// pipelineVersion is bumped when a release processes items differently. Each
// feed is then fetched in full once and its items updated in place.
//
// 2: code blocks keep their language when it is one class of several.
// 3: quote direction, code block contents, strip_selectors at the top level,
// tracking pixels, lead images.
// 4: blank images, lead image addresses, nested quotes.
// 5: quotes after an ellipsis.
// 6: entities in titles, text blocks, spaces in addresses, repeated GUIDs.
// 7: full texts with nothing to see, more tracking pixels.
// 8: stray percent signs, unusable item links, "#" images.
// 9: logins in addresses.
// 10: quotes after dashes, decades.
// 11: repeated entries, "data:" images, blocks in figures, links in code.
// 12: plain text in JSON and Atom feeds.
// 13: entries without a GUID.
// 14: full texts stripped of everything.
// 15: blank GUIDs and authors, quotes after images.
// 16: links from GUIDs, formatting in titles.
// 17: WordPress credits, authors named "none".
const pipelineVersion = 17

// currentOnlyKey ends the key of a current_only feed, whose items have IDs of their own.
const currentOnlyKey = "+current"

// settingsKey identifies the settings that shape fd's stored items. The part
// before the slash only calls for a full fetch; a change after it also means
// the stored items are replaced.
func (f *Fetcher) settingsKey(fd *firehose.Feed) string {
	// omitempty: an empty list and an absent one are the same setting.
	b, _ := json.Marshal(struct {
		Exclude     []string          `json:",omitempty"`
		Include     []string          `json:",omitempty"`
		ExcludeURL  []string          `json:",omitempty"`
		IncludeURL  []string          `json:",omitempty"`
		Strip       []string          `json:",omitempty"`
		RewriteHost map[string]string `json:",omitempty"`
		Timezone    string
		Typography  bool
		Highlight   bool
		Fields      *firehose.Fields `json:",omitempty"`
	}{
		fd.Exclude, fd.Include, fd.ExcludeURL, fd.IncludeURL, fd.StripSelectors,
		fd.RewriteHost, fd.Timezone, f.cfg.Settings.Typography, f.cfg.Settings.Highlight,
		fd.Fields,
	})
	selfTitled := fd.Title == "" // no title in config: use the feed's own
	// A longer retention may admit entries skipped before.
	retention := f.cfg.Settings.CacheRetention.D()
	key := fmt.Sprintf("%d,%t,%s/%x", pipelineVersion, selfTitled, retention, sha256.Sum256(b))
	if fd.CurrentOnly {
		key += currentOnlyKey
	}
	return key
}

// replacesItems reports whether going from one key to another invalidates the
// stored items. An unknown old key (a new or upgraded feed) does not.
func replacesItems(from, to string) bool {
	_, a, known := strings.Cut(from, "/")
	_, b, _ := strings.Cut(to, "/")
	return known && a != b
}

// unlistedItems returns the feed's stored items that its document no longer
// lists and its current filters accept, with host rewriting applied.
func (f *Fetcher) unlistedItems(ctx context.Context, res result) ([]*firehose.Item, error) {
	fd := res.feed
	stored, err := f.items.FindItems(ctx, firehose.ItemFilter{
		FeedID: fd.ID,
		Since:  f.Now().Add(-f.cfg.Settings.CacheRetention.D()),
	})
	if err != nil {
		return nil, err
	}
	have := make(map[string]bool, len(stored))
	for _, it := range stored {
		it.GUID = firehose.RewriteHost(it.GUID, fd.RewriteHost)
		have[it.GUID] = true
	}
	// A story is listed under its own GUID, or under one that differs only in its
	// host and is no other story's.
	listed := func(guid string) bool {
		return slices.ContainsFunc(res.listed[hostless(guid)], func(id string) bool {
			return id == guid || !have[id]
		})
	}
	var kept []*firehose.Item
	for _, it := range stored {
		if listed(it.GUID) {
			continue
		}
		it.URL = firehose.RewriteHost(it.URL, fd.RewriteHost)
		if !skipByFilters(fd, it.Title, it.BodyHTML, it.SummaryHTML, it.URL) {
			kept = append(kept, it)
		}
	}
	return kept, nil
}

func listedIdentities(parsed *gofeed.Feed, rules map[string]string) map[string][]string {
	listed := make(map[string][]string, len(parsed.Items))
	for _, id := range entryIDs(parsed) {
		key := hostless(id)
		listed[key] = append(listed[key], firehose.RewriteHost(id, rules))
	}
	return listed
}

// hostless is a GUID without its host, which rewrite_host may have changed
// under rules no longer in the config.
func hostless(guid string) string {
	u, err := url.Parse(guid)
	if err != nil || u.Host == "" {
		return guid
	}
	u.Host = ""
	return u.String()
}
