package feed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/mock"
)

func TestSettingsKey(t *testing.T) {
	base := currentKey(&firehose.Feed{})
	if got := currentKey(&firehose.Feed{Exclude: []string{}, RewriteHost: map[string]string{}}); got != base {
		t.Error("an empty setting must equal an absent one")
	}

	replaces := map[string]*firehose.Feed{
		"exclude":         {Exclude: []string{"x"}},
		"include":         {Include: []string{"x"}},
		"exclude_url":     {ExcludeURL: []string{"x"}},
		"include_url":     {IncludeURL: []string{"x"}},
		"strip_selectors": {StripSelectors: []string{"x"}},
		"rewrite_host":    {RewriteHost: map[string]string{"a": "b"}},
		"timezone":        {Timezone: "America/Edmonton"},
	}
	seen := map[string]string{base: "none"}
	for name, fd := range replaces {
		key := currentKey(fd)
		if prev, dup := seen[key]; dup {
			t.Errorf("%s and %s share a key", name, prev)
		}
		seen[key] = name
		if !replacesItems(base, key) || !replacesItems(key, base) {
			t.Errorf("%s: adding or removing it must replace stored items", name)
		}
	}

	titled := currentKey(&firehose.Feed{Title: "Mine"})
	if titled == base || replacesItems(base, titled) {
		t.Error("a title override calls for a full fetch, not a replacement")
	}
	if replacesItems("", base) {
		t.Error("an upgraded feed must keep its items")
	}

	cfg := testConfig()
	cfg.Settings.Typography = true
	if !replacesItems(base, NewFetcher(cfg, nil, nil).settingsKey(&firehose.Feed{})) {
		t.Error("typography: stored items must be replaced")
	}
}

// If the items cannot be stored, nothing may be recorded: saved validators
// would earn a 304 next time and the items would never arrive.
func TestFailedItemWriteLeavesFeedAlone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		_, _ = fmt.Fprint(w, rssBody("https://x.example"))
	}))
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	full := errors.New("disk full")
	h.fetcher.items = &mock.ItemService{
		UpsertItemsFn: func(context.Context, []*firehose.Item) error { return full },
	}
	if err := h.fetcher.Run(context.Background()); !errors.Is(err, full) {
		t.Errorf("run: %v", err)
	}
	if len(h.updates) != 0 {
		t.Errorf("feed updated despite the failed write: %+v", h.updates)
	}
}
