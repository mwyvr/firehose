package feed

import (
	"testing"

	"github.com/mmcdole/gofeed"
)

func TestEntriesWithoutGUID(t *testing.T) {
	const site = "https://x.example/"
	entry := func(link, title, date string) *gofeed.Item {
		return &gofeed.Item{Link: link, Title: title, Published: date}
	}
	for name, c := range map[string]struct {
		a, b *gofeed.Item
		same bool
	}{
		"own links":                {entry(site+"a", "T", ""), entry(site+"b", "T", ""), false},
		"repeated entry":           {entry(site+"a", "T", "1"), entry(site+"a", "T", "2"), true},
		"shared link":              {entry(site+"show", "One", ""), entry(site+"show", "Two", ""), false},
		"title only, other date":   {entry("", "Weekly", "1"), entry("", "Weekly", "2"), false},
		"title only, no date":      {entry("", "Weekly", ""), entry("", "Weekly", ""), true},
		"title is another's GUID":  {&gofeed.Item{GUID: "42"}, entry("", "42", "1"), false},
		"site link, percent title": {entry(site, "50% off", ""), entry(site, "50% on", ""), false},
	} {
		ids := entryIDs(&gofeed.Feed{Link: site, Items: []*gofeed.Item{c.a, nil, c.b}})
		if (ids[0] == ids[2]) != c.same || ids[1] != "" {
			t.Errorf("%s: %q", name, ids)
		}
	}

	// Listed one at a time.
	id := func(it *gofeed.Item) string { return entryIDs(&gofeed.Feed{Link: site, Items: []*gofeed.Item{it}})[0] }
	if id(entry(site, "One", "")) == id(entry(site, "Two", "")) {
		t.Error("entries that link to the site are one")
	}
	if got := id(entry(site+"a", "T", "")); got != site+"a" {
		t.Errorf("own link: %q", got)
	}
}
