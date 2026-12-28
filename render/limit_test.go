package render

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/mock"
)

// numbered returns n stories of a feed, newest first, an hour apart.
func numbered(feedID int64, n int) []*firehose.Item {
	var items []*firehose.Item
	for i := range n {
		it := fixedItem(fmt.Sprintf("f%d-%d", feedID, i), true)
		it.FeedID = feedID
		it.URL = fmt.Sprintf("https://%d.example/%d", feedID, i)
		it.Published = it.Published.Add(-time.Duration(i) * time.Hour)
		items = append(items, it)
	}
	return items
}

func titles(items []*firehose.Item) string {
	var out []string
	for _, it := range items {
		out = append(out, it.Title)
	}
	return strings.Join(out, " ")
}

func TestLimitPerFeed(t *testing.T) {
	a, b := numbered(1, 3), numbered(2, 3)
	mixed := func() []*firehose.Item { return []*firehose.Item{a[0], b[0], a[1], b[1], a[2], b[2]} }
	for _, tc := range []struct {
		name    string
		setting int
		feed    *int // feed 1
		want    string
	}{
		{"no limit", 0, nil, "f1-0 f2-0 f1-1 f2-1 f1-2 f2-2"},
		{"setting", 1, nil, "f1-0 f2-0"},
		{"feed tighter", 2, new(1), "f1-0 f2-0 f2-1"},
		{"feed unlimited", 1, new(0), "f1-0 f2-0 f1-1 f1-2"},
	} {
		cfg := testConfig(t)
		cfg.Settings.MaxItems = tc.setting
		r := newRenderer(t, cfg, nil)
		meta := map[int64]feedMeta{1: {conf: firehose.FeedConf{MaxItems: tc.feed}}, 2: {}}
		if got := titles(r.limitPerFeed(mixed(), meta)); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// A story shown as another feed's must not use up this feed's places.
func TestLimitCountsAfterMerging(t *testing.T) {
	cfg := atomConfig(t)
	cfg.Settings.Dedupe = true
	cfg.Settings.MaxItems = 1
	cfg.Feeds = append(cfg.Feeds, firehose.FeedConf{URL: "https://b.example/feed"})
	own := numbered(2, 3)
	origin := fixedItem("origin", true)
	origin.URL = own[0].URL
	origin.Published = own[0].Published.Add(-time.Minute) // earliest wins
	items := []*firehose.Item{own[0], origin, own[1], own[2]}
	r := newTwoFeedRenderer(t, cfg, items)
	_, f := renderAtom(t, r, "index.xml")
	page := readFile(t, filepath.Join(cfg.Settings.OutputDir, "index.html"))
	for _, title := range []string{"origin", "f2-1"} {
		if !strings.Contains(page, ">"+title+"</a>") {
			t.Errorf("the page lacks %s", title)
		}
	}
	if strings.Contains(page, "f2-2") {
		t.Error("the page goes over the limit")
	}
	if len(f.Items) != 2 {
		t.Errorf("the Atom feed has %d entries, want the page's 2", len(f.Items))
	}
}

func TestAtomItems(t *testing.T) {
	for _, tc := range []struct {
		setting int
		page    *int
		want    int
	}{{0, nil, 5}, {3, nil, 3}, {9, nil, 5}, {3, new(2), 2}, {3, new(0), 5}} {
		cfg := atomConfig(t)
		cfg.Settings.AtomItems, cfg.Outputs[0].AtomItems = tc.setting, tc.page
		r := newRenderer(t, cfg, numbered(1, 5))
		_, f := renderAtom(t, r, "index.xml")
		if len(f.Items) != tc.want || f.Items[0].Title != "f1-0" {
			t.Errorf("%+v: %d entries from %s", tc, len(f.Items), f.Items[0].Title)
		}
		if n := strings.Count(readFile(t, filepath.Join(cfg.Settings.OutputDir, "index.html")), "<article"); n != 5 {
			t.Errorf("atom_items cut the page to %d", n)
		}
	}
}

func TestHealthShownRespectsLimit(t *testing.T) {
	cfg := testConfig(t)
	cfg.Settings.MaxItems = 2
	r := newRenderer(t, cfg, nil)
	at := r.Now().Add(-time.Hour)
	r.items.(*mock.ItemService).ItemStatsFn = func(context.Context) ([]firehose.ItemStat, error) {
		return []firehose.ItemStat{{FeedID: 1, Published: at}, {FeedID: 1, Published: at}, {FeedID: 1, Published: at}}, nil
	}
	if err := r.RenderAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	health := readFile(t, filepath.Join(cfg.Settings.OutputDir, "firehose.html"))
	if !strings.Contains(health, "2 / 3") {
		t.Errorf("want 2 shown of 3 cached:\n%s", health)
	}
}
