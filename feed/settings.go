package feed

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

// Stored items are finished HTML: filters, selectors, host rewriting, dates,
// typography and highlighting were applied when they were fetched. A 304 would
// leave them as they were, so when any of those settings change the feed is
// fetched in full and, once that succeeds, its stored items are replaced.
// Stories the feed no longer lists stay as they were rendered, less any the
// new filters reject.
// Settings applied at render time (body, categories, windows) don't belong here.

// pipelineVersion is bumped when a release processes items differently. Each
// feed is then fetched in full once and its items updated in place.
//
// 2: code blocks keep their language when it is one class of several.
// 3: quote direction, code block contents, strip_selectors at the top level,
// tracking pixels, lead images.
// 4: blank images, lead image addresses, nested quotes.
// 5: quotes after an ellipsis.
// 6: entities in titles, text blocks, spaces in addresses, repeated GUIDs.
const pipelineVersion = 6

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
	}{
		fd.Exclude, fd.Include, fd.ExcludeURL, fd.IncludeURL, fd.StripSelectors,
		fd.RewriteHost, fd.Timezone, f.cfg.Settings.Typography, f.cfg.Settings.Highlight,
	})
	selfTitled := fd.Title == "" // no title in config: use the feed's own
	// A longer retention may admit entries skipped before.
	retention := f.cfg.Settings.CacheRetention.D()
	return fmt.Sprintf("%d,%t,%s/%x", pipelineVersion, selfTitled, retention, sha256.Sum256(b))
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
	stored, _, err := f.items.FindItems(ctx, firehose.ItemFilter{
		FeedID: fd.ID,
		Since:  f.Now().Add(-f.cfg.Settings.CacheRetention.D()),
	})
	if err != nil {
		return nil, err
	}
	var kept []*firehose.Item
	for _, it := range stored {
		if res.listed[hostless(it.GUID)] {
			continue
		}
		it.GUID = firehose.RewriteHost(it.GUID, fd.RewriteHost)
		it.URL = firehose.RewriteHost(it.URL, fd.RewriteHost)
		if !skipByFilters(fd, it.Title, it.BodyHTML, it.SummaryHTML, it.URL) {
			kept = append(kept, it)
		}
	}
	return kept, nil
}

func listedIdentities(parsed *gofeed.Feed) map[string]bool {
	listed := make(map[string]bool, len(parsed.Items))
	for _, entry := range parsed.Items {
		if entry != nil {
			listed[hostless(entryGUID(entry))] = true
		}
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
