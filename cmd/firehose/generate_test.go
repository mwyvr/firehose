package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/sqlite"
)

// movedSite serves a feed at /new, with /old permanently redirecting to it.
type movedSite struct {
	*httptest.Server
	full, notModified int
	status            int  // when non-zero, /new answers with this status
	movedBack         bool // /old serves the feed itself
}

func newMovedSite(t *testing.T) *movedSite {
	t.Helper()
	s := &movedSite{}
	serve := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			s.notModified++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		s.full++
		w.Header().Set("ETag", `"v1"`)
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>Moved</title>
<item><title>Dated item</title><link>https://x.example/1</link><guid>1</guid><pubDate>%s</pubDate></item>
<item><title>Undated item</title><link>https://x.example/2</link><guid>2</guid></item>
</channel></rss>`, time.Now().Add(-time.Hour).Format(time.RFC1123Z))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
		if s.movedBack {
			serve(w, r)
			return
		}
		http.Redirect(w, r, "/new", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/new", func(w http.ResponseWriter, r *http.Request) {
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		serve(w, r)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// generate runs a full forced pass in dir with the given feed URLs.
func generate(t *testing.T, dir string, urls ...string) {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "[settings]\noutput_dir = %q\ncache_db = %q\n", dir, filepath.Join(dir, "cache.db"))
	b.WriteString("[[output]]\nname = \"all\"\nfile = \"index.html\"\n")
	for _, u := range urls {
		fmt.Fprintf(&b, "[[feed]]\nurl = %q\ncategories = [\"a\"]\n", u)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runGenerate(context.Background(), path, true, ""); err != nil {
		t.Fatalf("generate: %v", err)
	}
}

// cached returns the single stored feed and a fingerprint of its items.
func cached(t *testing.T, dir string) (*firehose.Feed, string) {
	t.Helper()
	ctx := context.Background()
	db := sqlite.NewDB(filepath.Join(dir, "cache.db"), time.UTC)
	if err := db.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	feeds, err := sqlite.NewFeedService(db).FindFeeds(ctx, firehose.FeedFilter{})
	if err != nil || len(feeds) != 1 {
		t.Fatalf("want one feed, got %d (%v)", len(feeds), err)
	}
	items, err := sqlite.NewItemService(db).FindItems(ctx, firehose.ItemFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintln(&b, it.ID, it.GUID, it.Published)
	}
	return feeds[0], b.String()
}

func page(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMovedFeedKeepsItsCache(t *testing.T) {
	s, dir := newMovedSite(t), t.TempDir()
	oldURL, newURL := s.URL+"/old", s.URL+"/new"

	generate(t, dir, oldURL)
	first, items := cached(t, dir)
	if first.URL != oldURL || first.CanonicalURL != newURL {
		t.Fatalf("stored url %q canonical %q", first.URL, first.CanonicalURL)
	}
	same := func(when string) *firehose.Feed {
		t.Helper()
		f, got := cached(t, dir)
		if f.ID != first.ID || got != items {
			t.Errorf("%s: feed %d -> %d, items\n%s->\n%s", when, first.ID, f.ID, items, got)
		}
		return f
	}

	generate(t, dir, oldURL)
	generate(t, dir, oldURL)
	same("later runs")
	if s.full != 1 || s.notModified != 2 {
		t.Errorf("full fetches %d (want 1), 304s %d (want 2)", s.full, s.notModified)
	}
	if !strings.Contains(page(t, dir, "firehose.html"), newURL) {
		t.Error("health page does not say where the feed moved")
	}

	// The target failing for a run must not take the feed's items with it.
	s.status = http.StatusServiceUnavailable
	generate(t, dir, oldURL)
	same("target down")
	if !strings.Contains(page(t, dir, "index.html"), "Undated item") {
		t.Error("items vanished while the target was down")
	}

	// Doing what the health page asks keeps the feed's history.
	s.status = 0
	generate(t, dir, newURL)
	if f := same("config updated"); f.URL != newURL || f.CanonicalURL != "" {
		t.Errorf("after config update: url %q canonical %q", f.URL, f.CanonicalURL)
	}
	if strings.Contains(page(t, dir, "firehose.html"), "update config") {
		t.Error("health page still reports a move")
	}
}

func TestMovedFeedAndItsTargetBothConfigured(t *testing.T) {
	s, dir := newMovedSite(t), t.TempDir()
	for range 2 {
		generate(t, dir, s.URL+"/old", s.URL+"/new") // fails the test on error
	}
	if !strings.Contains(page(t, dir, "index.html"), "Dated item") {
		t.Error("item missing from the river")
	}
}

func TestDeadRedirectTargetIsForgotten(t *testing.T) {
	s, dir := newMovedSite(t), t.TempDir()
	generate(t, dir, s.URL+"/old")
	_, items := cached(t, dir)

	s.status, s.movedBack = http.StatusNotFound, true
	generate(t, dir, s.URL+"/old") // target is gone
	if f, _ := cached(t, dir); f.CanonicalURL != "" || f.ETag != "" || f.FailCount != 1 {
		t.Errorf("after 404: canonical %q etag %q fails %d", f.CanonicalURL, f.ETag, f.FailCount)
	}
	generate(t, dir, s.URL+"/old") // configured URL answers again
	f, got := cached(t, dir)
	if f.LastStatus != "" || f.FailCount != 0 || got != items {
		t.Errorf("did not recover: status %q fails %d", f.LastStatus, f.FailCount)
	}
}

func TestHealthPageSaysWhy(t *testing.T) {
	s, dir := newMovedSite(t), t.TempDir()
	s.status = http.StatusForbidden
	generate(t, dir, s.URL+"/new")
	if got := page(t, dir, "firehose.html"); !strings.Contains(got, "HTTP 403 Forbidden") {
		t.Error("no reason on the health page")
	}
	s.status = 0
	generate(t, dir, s.URL+"/new")
	if got := page(t, dir, "firehose.html"); strings.Contains(got, "HTTP 403") {
		t.Error("reason outlived the failure")
	}
}

// A feed that loads but shows nothing says why, also after a 304.
func TestHealthPageExplainsEmptyFeeds(t *testing.T) {
	item := func(title string, age time.Duration) string {
		return fmt.Sprintf(`<item><guid>%s</guid><title>%s</title><pubDate>%s</pubDate></item>`,
			title, title, time.Now().Add(-age).Format(time.RFC1123Z))
	}
	const day = 24 * time.Hour
	for _, x := range []struct{ name, items, want string }{
		{"empty", "", "the feed has no entries"},
		{"skipped", item("advert", day) + item("ancient", 90*day), "no entries kept: 1 filtered out, 1 older than cache_retention"},
		{"window", item("stale", 20*day), "nothing from the last 14 days"},
		{"fine", item("fresh", day) + item("advert", day), ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("If-None-Match") != "" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"1"`)
			_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>T</title>%s</channel></rss>`, x.items)
		}))
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		conf := fmt.Sprintf("[settings]\noutput_dir = %q\ncache_db = %q\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n[[feed]]\nurl = %q\nexclude = [\"advert\"]\n",
			dir, filepath.Join(dir, "cache.db"), srv.URL)
		if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if err := runGenerate(context.Background(), path, true, ""); err != nil {
				t.Fatal(err)
			}
			got := page(t, dir, "firehose.html")
			if !strings.Contains(got, x.want) || strings.Contains(got, "health__reason") != (x.want != "") {
				t.Errorf("%s: %q missing or unexpected reason", x.name, x.want)
			}
		}
		srv.Close()
	}
}

// A feed that empties says so while its older stories still show.
func TestHealthPageFlagsEmptiedFeed(t *testing.T) {
	const note = "the feed has no entries"
	items := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>T</title>%s</channel></rss>`, items)
	}))
	defer srv.Close()
	dir := t.TempDir()
	story := `<item><guid>1</guid><title>Kept story</title></item>`
	for i, x := range []struct {
		items string
		noted bool
	}{{story, false}, {"", true}, {story, false}} {
		items = x.items
		generate(t, dir, srv.URL)
		if got := page(t, dir, "firehose.html"); strings.Contains(got, note) != x.noted {
			t.Errorf("run %d: noted = %v", i, !x.noted)
		}
		if !strings.Contains(page(t, dir, "index.html"), "Kept story") {
			t.Errorf("run %d: story missing", i)
		}
	}
}

func TestFetchEverySkipsRunsAndHintClears(t *testing.T) {
	fetches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches++
		_, _ = fmt.Fprint(w, `<rss version="2.0"><channel><title>T</title><ttl>360</ttl></channel></rss>`)
	}))
	defer srv.Close()
	run := func(extra string) string {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "config.toml")
		conf := fmt.Sprintf("[settings]\noutput_dir = %q\ncache_db = %q\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n[[feed]]\nurl = %q\n%s\n",
			dir, filepath.Join(dir, "cache.db"), srv.URL, extra)
		if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		fetches = 0
		for range 2 {
			if err := runGenerate(context.Background(), path, false, ""); err != nil {
				t.Fatal(err)
			}
		}
		return page(t, dir, "firehose.html")
	}
	const hint = "asks for 6 hours between fetches"
	if got := run(""); fetches != 2 || !strings.Contains(got, hint) {
		t.Errorf("default: %d fetches, hint %v", fetches, strings.Contains(got, hint))
	}
	if got := run(`fetch_every = "6h"`); fetches != 1 || strings.Contains(got, hint) {
		t.Errorf("fetch_every: %d fetches, hint %v", fetches, strings.Contains(got, hint))
	}
}

func TestForceOneFeed(t *testing.T) {
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	conf := fmt.Sprintf("[settings]\noutput_dir = %q\ncache_db = %q\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n"+
		"[[feed]]\nurl = \"%s/peace\"\ntitle = \"Local News\"\n[[feed]]\nurl = \"%s/world\"\n",
		dir, filepath.Join(dir, "cache.db"), srv.URL, srv.URL)
	if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		args         []string
		peace, world int
		ok           bool
	}{
		{nil, 1, 1, true},
		{nil, 1, 1, true}, // both in backoff
		{[]string{"-force", "peace"}, 2, 1, true},
		{[]string{"-force", "local news"}, 3, 1, true},
		{[]string{"-force", srv.URL + "/world"}, 3, 2, true},
		{[]string{"-force", "http"}, 3, 2, false}, // both match
		{[]string{"-force", "nosuch"}, 3, 2, false},
		{[]string{"peace"}, 3, 2, false}, // not without -force
		{[]string{"-force"}, 4, 3, true},
	} {
		err := run(context.Background(), append([]string{"-config", path}, x.args...))
		if (err == nil) != x.ok || hits["/peace"] != x.peace || hits["/world"] != x.world {
			t.Errorf("%q: %v, fetched %v", x.args, err, hits)
		}
	}
}
