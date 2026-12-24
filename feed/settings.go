package feed

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mwyvr/firehose"
)

// Stored items are finished HTML: filters, selectors, host rewriting, dates,
// typography and highlighting were applied when they were fetched. A 304 would
// leave them as they were, so when any of those settings change the feed is
// fetched in full and, once that succeeds, its stored items are replaced.
// Settings applied at render time (body, categories, windows) don't belong here.

// pipelineVersion is bumped when a release processes items differently. Each
// feed is then fetched in full once and its items updated in place.
//
// 2: code blocks keep their language when it is one class of several.
// 3: quote direction, code block contents, strip_selectors at the top level,
// tracking pixels, lead images.
const pipelineVersion = 3

// settingsKey identifies the settings that shape fd's stored items. The part
// before the slash only calls for a full fetch; a change after it also means
// the stored items must go.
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
	return fmt.Sprintf("%d,%t/%x", pipelineVersion, selfTitled, sha256.Sum256(b))
}

// replacesItems reports whether going from one key to another invalidates the
// stored items. An unknown old key (a new or upgraded feed) does not.
func replacesItems(from, to string) bool {
	_, a, known := strings.Cut(from, "/")
	_, b, _ := strings.Cut(to, "/")
	return known && a != b
}
