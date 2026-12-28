package render

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/mock"
)

// atomConfig publishes full stories from every page.
func atomConfig(t *testing.T) *firehose.Config {
	cfg := testConfig(t)
	cfg.Settings.Atom = firehose.AtomFull
	cfg.Settings.BaseURL = "https://news.example.org/river"
	return cfg
}

// renderAtom renders the site and returns one feed, raw and parsed.
func renderAtom(t *testing.T, r *Renderer, file string) (string, *gofeed.Feed) {
	t.Helper()
	if err := r.RenderAll(context.Background()); err != nil {
		t.Fatalf("render: %v", err)
	}
	raw := readFile(t, filepath.Join(r.cfg.Settings.OutputDir, file))
	parsed, err := gofeed.NewParser().ParseString(raw)
	if err != nil {
		t.Fatalf("%s does not parse: %v\n%s", file, err, raw)
	}
	return raw, parsed
}

func TestAtomFeedPerPage(t *testing.T) {
	cfg := atomConfig(t)
	it := fixedItem(`Fish & <chips> "today"`, true)
	it.Author = "A. Writer"
	other := fixedItem("Elsewhere", true)
	other.URL, other.Categories = "https://a.example/posts/2", nil
	r := newRenderer(t, cfg, []*firehose.Item{it, other})

	raw, all := renderAtom(t, r, "index.xml")
	if len(all.Items) != 2 {
		t.Fatalf("index.xml has %d entries, want 2", len(all.Items))
	}
	e := all.Items[0]
	for _, c := range []struct{ what, got, want string }{
		{"feed title", all.Title, "firehose :: Everything"},
		{"feed page", all.Link, "https://news.example.org/river/index.html"},
		{"feed address", all.FeedLink, "https://news.example.org/river/index.xml"},
		{"feed updated", all.Updated, "2026-07-06T10:00:00Z"},
		{"title", e.Title, `Fish & <chips> "today"`},
		{"link", e.Link, it.URL},
		{"author", e.Authors[0].Name, "A. Writer"},
		{"published", e.Published, "2026-07-06T10:00:00Z"},
		{"content", e.Content, it.BodyHTML},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.what, c.got, c.want)
		}
	}
	if !strings.Contains(e.Description, "ten…") || strings.Contains(e.Description, "eleven") {
		t.Errorf("summary is not the excerpt: %q", e.Description)
	}
	if !strings.Contains(raw, "<title>A Feed</title>") {
		t.Error("the entry does not credit its feed")
	}

	_, tech := renderAtom(t, r, "tech.xml")
	if len(tech.Items) != 1 {
		t.Fatalf("tech.xml has %d entries, want its section's 1", len(tech.Items))
	}
	if tech.Items[0].GUID != e.GUID {
		t.Error("one story has different IDs in two feeds")
	}

	page := readFile(t, filepath.Join(cfg.Settings.OutputDir, "tech.html"))
	for _, want := range []string{
		`<link rel="alternate" type="application/atom+xml" title="firehose :: Tech" href="tech.xml">`,
		`<a href="tech.xml">Atom feed</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("tech.html missing %s", want)
		}
	}
}

func TestAtomOffByDefault(t *testing.T) {
	cfg := testConfig(t)
	r := newRenderer(t, cfg, []*firehose.Item{fixedItem("x", true)})
	if err := r.RenderAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Settings.OutputDir, "index.xml")); !os.IsNotExist(err) {
		t.Errorf("index.xml written with atom off (stat: %v)", err)
	}
	if strings.Contains(readFile(t, filepath.Join(cfg.Settings.OutputDir, "index.html")), "atom") {
		t.Error("the page links to an Atom feed it does not have")
	}
}

func TestAtomScopes(t *testing.T) {
	for _, tc := range []struct {
		name             string
		page, feed       firehose.AtomScope
		full             bool
		entries          int
		summary, content bool
	}{
		{"title", firehose.AtomTitle, "", true, 1, false, false},
		{"excerpt", firehose.AtomExcerpt, "", true, 1, true, false},
		{"full", firehose.AtomFull, "", true, 1, true, true},
		{"full, teaser only", firehose.AtomFull, "", false, 1, false, true},
		{"feed holds back", firehose.AtomFull, firehose.AtomExcerpt, true, 1, true, false},
		{"feed gives more", firehose.AtomTitle, firehose.AtomFull, true, 1, true, true},
		{"feed left out", firehose.AtomFull, firehose.AtomNone, true, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := atomConfig(t)
			cfg.Outputs[0].Atom = tc.page
			cfg.Feeds[0].Atom = tc.feed
			_, f := renderAtom(t, newRenderer(t, cfg, []*firehose.Item{fixedItem("x", tc.full)}), "index.xml")
			if len(f.Items) != tc.entries {
				t.Fatalf("%d entries, want %d", len(f.Items), tc.entries)
			}
			if tc.entries == 0 {
				return
			}
			if got := f.Items[0].Description != ""; got != tc.summary {
				t.Errorf("summary present = %v, want %v", got, tc.summary)
			}
			if got := f.Items[0].Content != ""; got != tc.content {
				t.Errorf("content present = %v, want %v", got, tc.content)
			}
		})
	}
}

// A story shared with a feed that is left out still goes out, from the other.
func TestAtomSharedStoryOutlivesLeftOutFeed(t *testing.T) {
	cfg := atomConfig(t)
	cfg.Settings.Dedupe = true
	cfg.Feeds = []firehose.FeedConf{
		{URL: "https://a.example/feed", Atom: firehose.AtomNone},
		{URL: "https://b.example/feed"},
	}
	a, b := fixedItem("Shared", true), fixedItem("Shared", true)
	b.FeedID = 2
	_, f := renderAtom(t, newTwoFeedRenderer(t, cfg, []*firehose.Item{a, b}), "index.xml")
	if len(f.Items) != 1 {
		t.Fatalf("%d entries, want the other feed's copy", len(f.Items))
	}
	// and the page is unaffected
	if page := readFile(t, filepath.Join(cfg.Settings.OutputDir, "index.html")); !strings.Contains(page, "also via") {
		t.Error("the page no longer merges the story")
	}
}

func TestAtomIDsStable(t *testing.T) {
	id := func(feedURL, base string) string {
		cfg := atomConfig(t)
		cfg.Settings.BaseURL = base
		it := fixedItem("x", true) // a new cache ID every time
		it.GUID = "g1"
		return atomEntryFor(t, cfg, it, feedURL).ID
	}
	want := id("https://u:old@a.example/feed", "https://one.example/")
	if got := id("https://u:new@a.example/feed", "https://two.example/"); got != want {
		t.Errorf("a new password, cache, or base_url changed the ID: %s, want %s", got, want)
	}
	if got := id("https://b.example/feed", "https://one.example/"); got == want {
		t.Error("two feeds using one GUID share an ID")
	}
}

func atomEntryFor(t *testing.T, cfg *firehose.Config, it *firehose.Item, feedURL string) atomEntry {
	t.Helper()
	r := newRenderer(t, cfg, nil)
	fm := feedMeta{title: "F", conf: firehose.FeedConf{URL: feedURL}}
	return r.atomEntry(it, cfg.ToOutputs()[0], fm, cfg.Settings.BaseURL+"index.html")
}

func TestAtomKeepsFeedAddressPrivate(t *testing.T) {
	cfg := atomConfig(t)
	cfg.Feeds[0].URL = "https://u:hunter2@a.example/feed?token=s3cret"
	r := newRenderer(t, cfg, []*firehose.Item{fixedItem("x", true)})
	r.feeds = feedsAt(cfg.Feeds[0].URL)
	raw, _ := renderAtom(t, r, "index.xml")
	for _, secret := range []string{"hunter2", "s3cret"} {
		if strings.Contains(raw, secret) {
			t.Errorf("index.xml gives away %q", secret)
		}
	}
}

func TestAtomLinklessAndUnnamed(t *testing.T) {
	cfg := atomConfig(t)
	it := fixedItem("", true)
	it.URL, it.GUID = "", "g1"
	_, f := renderAtom(t, newRenderer(t, cfg, []*firehose.Item{it}), "index.xml")
	e := f.Items[0]
	if want := "https://news.example.org/river/index.html#i-" + anchorID("https://a.example/feed", it); e.Link != want {
		t.Errorf("link = %q, want the story on the page, %q", e.Link, want)
	}
	if e.Title != "(untitled)" || e.Authors[0].Name != "A Feed" {
		t.Errorf("title %q, author %q", e.Title, e.Authors[0].Name)
	}
}

func TestAtomSurvivesControlCharacters(t *testing.T) {
	it := fixedItem("bell\x07 ]]> end", true)
	it.BodyHTML = "<p>null\x00 and \x0b tab ]]></p>"
	_, f := renderAtom(t, newRenderer(t, atomConfig(t), []*firehose.Item{it}), "index.xml")
	if len(f.Items) != 1 || !strings.HasSuffix(f.Items[0].Title, "]]> end") {
		t.Errorf("items = %+v", f.Items)
	}
}

func TestAtomEmptyPage(t *testing.T) {
	raw, f := renderAtom(t, newRenderer(t, atomConfig(t), nil), "index.xml")
	if len(f.Items) != 0 || !strings.Contains(raw, "<updated>") {
		t.Errorf("an empty feed still needs a date:\n%s", raw)
	}
}

// Readers poll the file, and web servers go by its time and size.
func TestAtomUnchangedFileIsLeftAlone(t *testing.T) {
	cfg := atomConfig(t)
	items := []*firehose.Item{fixedItem("x", true)}
	r := newRenderer(t, cfg, items)
	renderAtom(t, r, "index.xml")
	path := filepath.Join(cfg.Settings.OutputDir, "index.xml")
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	modified := func() time.Time {
		t.Helper()
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.ModTime()
	}

	r.Now = func() time.Time { return time.Date(2026, 7, 11, 13, 0, 0, 0, time.UTC) }
	renderAtom(t, r, "index.xml")
	if !modified().Equal(old) {
		t.Error("an unchanged feed was written again")
	}
	items[0].Title = "y"
	renderAtom(t, r, "index.xml")
	if modified().Equal(old) {
		t.Error("a changed feed was not written")
	}
}

func TestAtomInSubdirectory(t *testing.T) {
	cfg := atomConfig(t)
	cfg.Outputs[1].File = "/topics/web tech.html"
	r := newRenderer(t, cfg, []*firehose.Item{fixedItem("x", true)})
	_, f := renderAtom(t, r, "topics/web tech.xml")
	if want := "https://news.example.org/river/topics/web%20tech.xml"; f.FeedLink != want {
		t.Errorf("feed address = %q, want %q", f.FeedLink, want)
	}
	if page := readFile(t, filepath.Join(cfg.Settings.OutputDir, "topics/web tech.html")); !strings.Contains(page, `href="../topics/web%20tech.xml"`) {
		t.Error("the page does not link to its feed")
	}
}

func feedsAt(url string) firehose.FeedService {
	return &mock.FeedService{
		FindFeedsFn: func(context.Context, firehose.FeedFilter) ([]*firehose.Feed, int, error) {
			return []*firehose.Feed{{ID: 1, URL: url, Title: "A Feed"}}, 1, nil
		},
	}
}

func TestAtomLinksAreValidAddresses(t *testing.T) {
	it := fixedItem("x", true)
	it.URL = "https://a.example/a b/é%20c?q=<1>&r=2#f"
	_, f := renderAtom(t, newRenderer(t, atomConfig(t), []*firehose.Item{it}), "index.xml")
	if want := "https://a.example/a%20b/%C3%A9%20c?q=%3C1%3E&r=2#f"; f.Items[0].Link != want {
		t.Errorf("link = %q, want %q", f.Items[0].Link, want)
	}
}

// A local feed's relative links mean the same in the feed as on the page.
func TestAtomRelativeLinks(t *testing.T) {
	cfg := atomConfig(t)
	cfg.Outputs[1].File = "topics/tech.html"
	raw, _ := renderAtom(t, newRenderer(t, cfg, []*firehose.Item{fixedItem("x", true)}), "topics/tech.xml")
	if want := `xml:base="https://news.example.org/river/topics/"`; !strings.Contains(raw, want) {
		t.Errorf("missing %s", want)
	}
}
