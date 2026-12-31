package render

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

func TestSameStory(t *testing.T) {
	at := time.Date(2026, 12, 31, 19, 45, 15, 0, time.UTC)
	midnight := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	const text = "Police have warned of a sharp spike in thefts of catalytic converters."
	for _, x := range []struct {
		name, title  string
		feedA, feedB int64
		timeA, timeB time.Time
		textA, textB string
		want         bool
	}{
		{"same second", "Thefts surge", 1, 2, at, at, "One text.", "Another.", true},
		{"same second, one feed's sections", "Thefts surge", 1, 1, at, at, "", "", true},
		{"dateline added, hours later", "Thefts surge", 1, 2, at, at.Add(5 * time.Hour), text, "PRINCE GEORGE, B.C. — " + text, true},
		{"cut shorter", "Thefts surge", 1, 2, at, at.Add(time.Hour), text, "Police have warned of a sharp…", true},
		{"a week later", "Thefts surge", 1, 2, at, at.Add(7 * 24 * time.Hour), text, text, false},
		{"other text", "2026 Year in Review", 1, 2, midnight, midnight, "As 2026 comes to a close, we look back.", "Our first child, a new job, and no more braces.", false},
		{"only dates, no text", "Council Highlights", 1, 2, midnight, midnight, "Continue reading", "Continue reading", false},
		{"text is the title", "Notice of Public Hearing", 1, 2, midnight, midnight, "Notice of public hearing", "Notice of public hearing", false},
		{"title, then other text", "Notice of Public Hearing", 1, 2, midnight, midnight, "Notice of public hearing on zoning in Taylor", "Notice of public hearing for the Fernie budget", false},
		{"one feed's updates", "Public Notice", 1, 1, at, at.Add(time.Hour), text, text, false},
		{"one feed's quakes", "M 5.0 - South Sandwich Islands region", 1, 1, at, at.Add(48 * time.Hour), "", "", false},
	} {
		a := &firehose.Item{FeedID: x.feedA, Title: x.title, Published: x.timeA, BodyHTML: "<p>" + x.textA + "</p>"}
		b := &firehose.Item{FeedID: x.feedB, Title: x.title, Published: x.timeB, SummaryHTML: "<p>" + x.textB + "</p>"}
		if sameStory(a, b) != x.want || sameStory(b, a) != x.want {
			t.Errorf("%s: want %t", x.name, x.want)
		}
	}
}

func TestUndatedTimeIsNoEvidence(t *testing.T) {
	at := time.Date(2026, 12, 31, 19, 45, 15, 0, time.UTC)
	a := &firehose.Item{FeedID: 1, Title: "Public Notice", Published: at, Undated: true}
	b := &firehose.Item{FeedID: 2, Title: "Public Notice", Published: at, Undated: true}
	if sameStory(a, b) {
		t.Error("merged for being fetched together")
	}
}

func TestDedupeSyndicated(t *testing.T) {
	meta := map[int64]feedMeta{1: {title: "Home"}, 2: {title: "Away"}, 3: {title: "Third"}}
	order := map[int64]int{1: 0, 2: 1, 3: 2}
	at := time.Date(2026, 12, 31, 19, 45, 15, 0, time.UTC)
	const text = "<p>Police have warned of a sharp spike in thefts.</p>"
	item := func(feedID int64, link, title string, after time.Duration, full bool) *firehose.Item {
		return &firehose.Item{FeedID: feedID, URL: link, Title: title, Published: at.Add(after), BodyHTML: text, FullContent: full}
	}
	// The home paper is last, and without the full text. Away's own link is in Third too.
	home := item(1, "https://home.example/1", "Thefts surge, police say", 3*time.Hour, false)
	away := item(2, "https://away.example/1", "Thefts Surge, Police Say", 0, true)
	third := item(3, "https://away.example/1?utm_source=x", "From Away", time.Hour, false)
	other := item(3, "https://third.example/2", "Another story", 0, true)
	kept, also := dedupeItems([]*firehose.Item{home, third, away, other}, meta, order)
	if len(kept) != 2 || kept[0] != home || kept[1] != other {
		t.Fatalf("kept %v", kept)
	}
	if got := strings.Join(also[home], ","); got != "Away,Third" {
		t.Errorf("also via %q", got)
	}
}

func TestAlsoViaCount(t *testing.T) {
	r := newRenderer(t, testConfig(t), nil)
	for _, x := range []struct {
		more int
		want string
	}{
		{0, `title="All"><span>also via A</span></span>`},
		{5, `title="All"><span>also via A</span> +5</span>`},
	} {
		var b strings.Builder
		if err := r.river.Execute(&b, pageView{Items: []itemView{{AlsoVia: "A", AlsoMore: x.more, AlsoAll: "All"}}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), x.want) {
			t.Errorf("%d more: no %s", x.more, x.want)
		}
	}
}

func TestDayHeadings(t *testing.T) {
	cfg := testConfig(t)
	cfg.Location = time.FixedZone("", -7*3600)
	var items []*firehose.Item
	for i, at := range []string{"2026-07-06T06:30:00Z", "2026-07-05T20:00:00Z", "2026-07-05T06:59:00Z"} {
		it := fixedItem("Story "+string(rune('A'+i)), true)
		it.GUID, it.URL = at, "https://a.example/"+at
		it.Published, _ = time.Parse(time.RFC3339, at)
		items = append(items, it)
	}
	if err := newRenderer(t, cfg, items).RenderAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	page := readFile(t, filepath.Join(cfg.Settings.OutputDir, "index.html"))
	last := -1
	for _, want := range []string{`class="day">Sunday, July 5<`, "Story A", "Story B", `class="day">Saturday, July 4<`, "Story C"} {
		at := strings.Index(page, want)
		if at <= last {
			t.Errorf("%s is missing or out of order", want)
		}
		last = at
	}
	if n := strings.Count(page, `class="day"`); n != 2 {
		t.Errorf("%d days", n)
	}
}

func TestDedupeGoogleNews(t *testing.T) {
	meta := map[int64]feedMeta{1: {title: "Search (Google News)"}, 2: {title: "Energeticcity"}, 3: {title: "City of Fernie"}}
	order := map[int64]int{1: 0, 2: 1, 3: 2} // the search is first, but still gives way
	at := time.Date(2026, 12, 31, 17, 8, 53, 0, time.UTC)
	const long = "Fort St. John teenager has aspirations to be in medicine"
	for _, x := range []struct {
		name, google, title string
		feedID              int64
		after               time.Duration
		want                int
	}{
		{"same paper", "Stories to Watch - Energeticcity", "Stories to Watch", 2, 2 * time.Minute, 1},
		{"other paper, long title", long + " - The Spec", long, 2, 2 * time.Hour, 1},
		{"other town, short title", "2026 Year in Review - City of Prince George", "2026 Year in Review", 3, 12 * time.Hour, 2},
		{"days apart", long + " - Energeticcity", long, 2, 72 * time.Hour, 2},
		{"other story", "Huskies return - Energeticcity", long, 2, 0, 2},
	} {
		google := &firehose.Item{FeedID: 1, URL: "https://news.google.com/rss/articles/x?oc=5", Title: x.google, Published: at.Add(x.after)}
		paper := &firehose.Item{FeedID: x.feedID, URL: "https://paper.example/1", Title: x.title, Published: at}
		kept, also := dedupeItems([]*firehose.Item{google, paper}, meta, order)
		if len(kept) != x.want || len(kept) == 1 && kept[0] != paper {
			t.Errorf("%s: kept %d", x.name, len(kept))
		}
		if len(also[paper]) != 0 {
			t.Errorf("%s: also via %v", x.name, also[paper])
		}
	}
	// The same words from a paper that writes its own name in titles are left alone.
	if title, publisher := splitPublisher(&firehose.Item{URL: "https://paper.example/1", Title: "A - B"}); title != "A - B" || publisher != "" {
		t.Errorf("%q, %q", title, publisher)
	}
}
