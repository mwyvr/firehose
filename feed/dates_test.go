package feed

import (
	_ "time/tzdata"

	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

// Dates taken from a live Govstack feed, none of which gofeed reads.
func TestParseLooseDateGovstack(t *testing.T) {
	cases := []struct {
		raw  string
		want time.Time
	}{
		{"Tue, 14 July 2026 23:00:00", time.Date(2026, 7, 14, 23, 0, 0, 0, time.UTC)},
		{"Mon, 06 June 2022 16:00:00", time.Date(2022, 6, 6, 16, 0, 0, 0, time.UTC)},
		{"Wed, 11 October 2023 16:00:00", time.Date(2023, 10, 11, 16, 0, 0, 0, time.UTC)},
		{"Wed, 11 February 2026 17:05:00", time.Date(2026, 2, 11, 17, 5, 0, 0, time.UTC)},
		{"Fri, 12 December 2025 23:00:00", time.Date(2025, 12, 12, 23, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		got, ok := parseLooseDate(tc.raw, time.UTC)
		if !ok {
			t.Errorf("%q: not parsed", tc.raw)
			continue
		}
		if !got.Equal(tc.want) {
			t.Errorf("%q: got %v want %v", tc.raw, got, tc.want)
		}
	}
	if _, ok := parseLooseDate("not a date at all", time.UTC); ok {
		t.Error("garbage must not parse")
	}
	if _, ok := parseLooseDate("", time.UTC); ok {
		t.Error("empty must not parse")
	}
}

// The same dates through a whole run.
func TestGovstackFeedEndToEnd(t *testing.T) {
	fresh := looseAgo(2 * time.Hour)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title/>
<item><title>Foo Title</title><link>http://%s/a</link>
<pubDate>%s</pubDate></item>
<item><title>New Foo in Fooville</title><link>http://%s/b</link>
<pubDate>Mon, 06 June 2022 16:00:00</pubDate></item>
</channel></rss>`, r.Host, fresh, r.Host)
	}))
	defer srv.Close()

	fd := &firehose.Feed{ID: 1, URL: srv.URL}
	h := newHarness(t, []*firehose.Feed{fd})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.upserts) != 1 || len(h.upserts[0]) != 1 {
		t.Fatalf("want exactly the fresh item stored (2022 falls to retention), got %+v", h.upserts)
	}
	it := h.upserts[0][0]
	if it.Title != "Foo Title" {
		t.Fatalf("wrong survivor: %s", it.Title)
	}
	want, err := time.ParseInLocation("Mon, 2 January 2006 15:04:05", fresh, time.UTC)
	if err != nil {
		t.Fatalf("fixture date unparseable: %v", err)
	}
	if !it.Published.Equal(want) {
		t.Errorf("rescued date wrong: got %v want %v", it.Published, want)
	}
}

func TestResolvePublishedTiers(t *testing.T) {
	cases := []struct {
		name string
		body string
		tier string
	}{
		{"standard", `<pubDate>Mon, 13 Jul 2026 09:00:00 -0700</pubDate>`, DateFromFeed},
		{"govstack", `<pubDate>Tue, 14 July 2026 23:00:00</pubDate>`, DateRescued},
		{"garbage", `<pubDate>whenever</pubDate>`, DateNone},
		{"dateless", ``, DateNone},
	}
	for _, tc := range cases {
		p := &Probe{}
		body := `<rss version="2.0"><channel><title>T</title><item><title>X</title>` +
			`<link>https://x.example/a</link>` + tc.body + `</item></channel></rss>`
		if _, err := analyzeProbeBody(p, []byte(body), "https://x.example/feed", ProbeRequest{}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if p.First == nil || p.First.PublishedTier != tc.tier {
			t.Errorf("%s: tier = %q, want %q", tc.name, p.First.PublishedTier, tc.tier)
		}
	}
}

// firehose test counts how each entry's date was found.
func TestProbeDateStats(t *testing.T) {
	body := `<rss version="2.0"><channel><title>T</title>
<item><title>A</title><link>https://x.example/a</link><pubDate>Mon, 13 Jul 2026 09:00:00 -0700</pubDate></item>
<item><title>B</title><link>https://x.example/b</link><pubDate>Tue, 14 July 2026 23:00:00</pubDate></item>
<item><title>C</title><link>https://x.example/c</link><pubDate>eventually</pubDate></item>
<item><title>D</title><link>https://x.example/d</link></item>
</channel></rss>`
	p := &Probe{}
	if _, err := analyzeProbeBody(p, []byte(body), "https://x.example/feed", ProbeRequest{}); err != nil {
		t.Fatal(err)
	}
	if p.DatesFeed != 1 || p.DatesRescued != 1 || p.DatesUnparsed != 2 {
		t.Errorf("stats = feed:%d rescued:%d unparsed:%d, want 1/1/2",
			p.DatesFeed, p.DatesRescued, p.DatesUnparsed)
	}
	if p.First.PublishedRaw == "" {
		t.Error("first item's raw date string must be captured for diagnostics")
	}
}

// The same text is a different time in another zone, or in summer.
func TestParseLooseDateInLocation(t *testing.T) {
	edm, err := time.LoadLocation("America/Edmonton")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	july, ok := parseLooseDate("Mon, 13 July 2026 12:00:00", edm)
	if !ok {
		t.Fatal("rescue failed")
	}
	if got := july.UTC().Hour(); got != 18 { // MDT = UTC-6
		t.Errorf("July noon Edmonton = %d UTC, want 18", got)
	}
	jan, ok := parseLooseDate("Mon, 12 January 2026 12:00:00", edm)
	if !ok {
		t.Fatal("rescue failed")
	}
	if got := jan.UTC().Hour(); got != 19 { // MST = UTC-7
		t.Errorf("January noon Edmonton = %d UTC, want 19", got)
	}
	utc, _ := parseLooseDate("Mon, 13 July 2026 12:00:00", time.UTC)
	if utc.Hour() != 12 {
		t.Errorf("UTC parse moved: %v", utc)
	}
}

func TestZonelessDatesUseFeedZone(t *testing.T) {
	loc := feedLocation("America/Edmonton")
	at := func(h, m, s int, loc *time.Location) time.Time { return time.Date(2006, 1, 2, h, m, s, 0, loc) }
	for raw, want := range map[string]time.Time{
		"Mon, 2 January 2006 15:04:05": at(15, 4, 5, loc),
		"Mon, 2 Jan 2006 15:04:05":     at(15, 4, 5, loc),
		"2 January 2006 15:04:05":      at(15, 4, 5, loc),
		"2006-01-02 15:04:05":          at(15, 4, 5, loc),
		"2006-01-02T15:04:05":          at(15, 4, 5, loc),
		"2006-01-02 15:04":             at(15, 4, 0, loc),
		"Mon, 2 Jan 2006 15:04":        at(15, 4, 0, loc),
		"Mon Jan  2 15:04:05 2006":     at(15, 4, 5, loc),
		"January 2, 2006 3:04 PM":      at(15, 4, 0, loc),
		"2006-01-02":                   at(0, 0, 0, loc),
		"02-01-2006":                   at(0, 0, 0, loc),

		"2006-01-02T15:04:05Z":            at(15, 4, 5, time.UTC),
		"2006-01-02T15:04:05+05:00":       at(10, 4, 5, time.UTC),
		"2006-01-02T15:04-07:00":          at(22, 4, 0, time.UTC),
		"Mon, 02 Jan 2006 15:04:05 -0700": at(22, 4, 5, time.UTC),
		"Mon Jan 02 15:04:05 -0700 2006":  at(22, 4, 5, time.UTC),
		"Mon, 02 Jan 2006 15 -0700":       at(22, 0, 0, time.UTC),
		"02 Jan 06 15:04 PST":             at(23, 4, 0, time.UTC),
		"Mon, 02 Jan 2006 15:04:05 GMT":   at(15, 4, 5, time.UTC),
	} {
		p, err := gofeed.NewParser().ParseString(`<rss version="2.0"><channel><item><pubDate>` + raw + `</pubDate></item></channel></rss>`)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := resolvePublished(p.Items[0], loc)
		if !got.Equal(want) {
			t.Errorf("%q: %v, want %v", raw, got, want)
		}
	}
}
