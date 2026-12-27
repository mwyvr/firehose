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

	"github.com/mwyvr/firehose/sqlite"
)

// site is a feed at /feed that honours conditional requests; /old/feed
// permanently redirects to it.
type site struct {
	*httptest.Server
	title, items      string
	etag              string
	status            int // when non-zero, answer with this
	full, notModified int
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{title: "Site", etag: `"v1"`}
	mux := http.NewServeMux()
	mux.HandleFunc("/feed", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.status != 0:
			w.WriteHeader(s.status)
		case r.Header.Get("If-None-Match") == s.etag:
			s.notModified++
			w.WriteHeader(http.StatusNotModified)
		default:
			s.full++
			w.Header().Set("ETag", s.etag)
			_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>%s</title>%s</channel></rss>`, s.title, s.items)
		}
	})
	mux.HandleFunc("/old/feed", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/feed", http.StatusMovedPermanently)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func entry(name, link string) string {
	return fmt.Sprintf(`<item><title>%s</title><link>%s</link><guid>%s</guid><pubDate>%s</pubDate></item>`,
		name, link, link, time.Now().Add(-time.Hour).Format(time.RFC1123Z))
}

// pass runs a generate with one feed block and returns the river.
func pass(t *testing.T, dir, feed string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	body := fmt.Sprintf("[settings]\noutput_dir = %q\ncache_db = %q\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n[[feed]]\n%s\n",
		dir, filepath.Join(dir, "cache.db"), feed)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runGenerate(context.Background(), path, true, ""); err != nil {
		t.Fatalf("generate: %v", err)
	}
	return page(t, dir, "index.html")
}

func wantShown(t *testing.T, when, river string, shown, hidden []string) {
	t.Helper()
	for _, s := range shown {
		if !strings.Contains(river, s) {
			t.Errorf("%s: %q missing", when, s)
		}
	}
	for _, s := range hidden {
		if strings.Contains(river, s) {
			t.Errorf("%s: %q still shown", when, s)
		}
	}
}

func TestChangedFilterReplacesStoredItems(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	good, ad := entry("Good story", "https://x.example/1"), entry("Sponsored story", "https://x.example/2")
	s.items = good + ad
	plain := fmt.Sprintf("url = %q", s.URL+"/feed")
	filtered := plain + "\nexclude = [\"sponsored\"]"

	wantShown(t, "no filter", pass(t, dir, plain), []string{"Good story", "Sponsored story"}, nil)

	// A failed fetch must leave everything in place, and the change pending.
	s.status = http.StatusForbidden
	wantShown(t, "filter added, site down", pass(t, dir, filtered), []string{"Good story", "Sponsored story"}, nil)
	s.status = 0

	// The document itself has not changed: only a full fetch gets past the 304.
	wantShown(t, "filter added", pass(t, dir, filtered), []string{"Good story"}, []string{"Sponsored story"})
	if s.full != 2 {
		t.Errorf("full fetches = %d, want 2", s.full)
	}
	wantShown(t, "unchanged", pass(t, dir, filtered), []string{"Good story"}, []string{"Sponsored story"})
	if s.full != 2 || s.notModified != 1 {
		t.Errorf("settled feed: %d full fetches, %d 304s; want 2 and 1", s.full, s.notModified)
	}
	wantShown(t, "filter removed", pass(t, dir, plain), []string{"Good story", "Sponsored story"}, nil)

	// An empty document is no reason to drop what is stored.
	s.items = ""
	wantShown(t, "filter added, empty document", pass(t, dir, filtered), []string{"Good story"}, nil)
	s.items = good + ad
	wantShown(t, "document back", pass(t, dir, filtered), []string{"Good story"}, []string{"Sponsored story"})
}

func TestChangedRewriteHostLeavesNoDuplicates(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.items = entry("Story", "https://wrong.example/1")
	plain := fmt.Sprintf("url = %q", s.URL+"/feed")
	pass(t, dir, plain)
	river := pass(t, dir, plain+"\nrewrite_host = { \"wrong.example\" = \"right.example\" }")
	wantShown(t, "rewritten", river, []string{"https://right.example/1"}, []string{"wrong.example"})
}

func TestTitleFollowsFeedUnlessOverridden(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.items = entry("Story", "https://x.example/1")
	plain := fmt.Sprintf("url = %q", s.URL+"/feed")

	wantShown(t, "first", pass(t, dir, plain), []string{"Site"}, nil)
	s.title, s.etag = "Renamed", `"v2"`
	wantShown(t, "renamed", pass(t, dir, plain), []string{"Renamed"}, nil)
	wantShown(t, "override", pass(t, dir, plain+"\ntitle = \"Mine\""), []string{"Mine"}, []string{"Renamed"})
	wantShown(t, "override removed", pass(t, dir, plain), []string{"Renamed"}, []string{"Mine"})

	// A feed that stops naming itself keeps its last title, but not an override.
	s.title, s.etag = "", `"v3"`
	wantShown(t, "blank", pass(t, dir, plain), []string{"Renamed"}, nil)
	pass(t, dir, plain+"\ntitle = \"Mine\"")
	wantShown(t, "override removed, blank", pass(t, dir, plain), []string{"Story"}, []string{"Mine"})
}

// Relative links resolve against where the document was found, from the first
// fetch on: a 304 would never correct them.
func TestMovedFeedRelativeLinks(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.items = entry("Story", "post")
	river := pass(t, dir, fmt.Sprintf("url = %q", s.URL+"/old/feed"))
	wantShown(t, "first run", river, []string{s.URL + "/post"}, []string{"/old/post"})
}

// Upgrading fetches every feed in full once, repairing stored items without
// dropping those the feed no longer lists.
func TestUpgradeUpdatesItemsInPlace(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.items = entry("Older story", "https://x.example/1") + entry("Story", "https://x.example/2")
	feed := fmt.Sprintf("url = %q", s.URL+"/feed")
	pass(t, dir, feed)

	ctx := context.Background()
	db := sqlite.NewDB(filepath.Join(dir, "cache.db"), time.UTC)
	if err := db.Open(ctx); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE item SET url = 'https://broken.example/' WHERE title = 'Story'`,
		`ALTER TABLE feed DROP COLUMN settings_key`,
		`DELETE FROM schema_migrations WHERE name = '0003_settings_key.sql'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	s.items = entry("Story", "https://x.example/2")
	wantShown(t, "upgraded", pass(t, dir, feed), []string{"Older story", "https://x.example/2"}, []string{"broken.example"})
	pass(t, dir, feed)
	if s.full != 2 || s.notModified != 1 {
		t.Errorf("%d full fetches, %d 304s; want 2 and 1", s.full, s.notModified)
	}
}

// Credentials in a feed's address must reach the server and nothing we publish
// or log.
func TestFeedCredentialsStayPrivate(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, auth, _ = r.BasicAuth()
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title></title>%s<item><title>No link</title><guid>2</guid>
<pubDate>%s</pubDate><description>&lt;p&gt;&lt;a href="/more"&gt;more&lt;/a&gt; &lt;img src="/pic.jpg"&gt;&lt;/p&gt;</description></item></channel></rss>`,
			entry("Relative", "post"), time.Now().Add(-time.Hour).Format(time.RFC1123Z))
	}))
	defer srv.Close()

	dir := t.TempDir()
	pass(t, dir, fmt.Sprintf("url = %q", strings.Replace(srv.URL, "http://", "http://user:s3cret@", 1)+"/feed"))
	if auth != "s3cret" {
		t.Errorf("credentials not sent: %q", auth)
	}
	for _, name := range []string{"index.html", "firehose.html"} {
		if strings.Contains(page(t, dir, name), "s3cret") {
			t.Errorf("%s publishes the password", name)
		}
	}
	wantShown(t, "links", page(t, dir, "index.html"), []string{srv.URL + "/post", srv.URL + "/more", srv.URL + "/pic.jpg"}, nil)
}

// Stories that have left the feed's document survive a settings change, unless
// the new filters reject them.
func TestChangedSettingsKeepUnlistedStories(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	plain := fmt.Sprintf("url = %q", s.URL+"/feed")
	s.items = entry("Older story", "https://wrong.example/1") + entry("Older sponsored", "https://wrong.example/2")
	pass(t, dir, plain)
	s.items, s.etag = entry("Fresh story", "https://wrong.example/3"), `"v2"`
	pass(t, dir, plain)

	filtered := plain + "\nexclude = [\"sponsored\"]"
	wantShown(t, "filter added", pass(t, dir, filtered), []string{"Older story", "Fresh story"}, []string{"Older sponsored"})

	// Each rule change leaves one copy of every story, listed or not.
	for _, host := range []string{"right.example", "other.example"} {
		river := pass(t, dir, filtered+fmt.Sprintf("\nrewrite_host = { \"wrong.example\" = %q, \"right.example\" = %q }", host, host))
		wantShown(t, host, river, []string{"https://" + host + "/1", "https://" + host + "/3"}, []string{"wrong.example"})
		for _, title := range []string{"Older story", "Fresh story"} {
			if n := strings.Count(river, ">"+title+"<"); n != 1 {
				t.Errorf("%s: %q shown %d times", host, title, n)
			}
		}
	}
	river := pass(t, dir, filtered)
	wantShown(t, "rules removed", river, []string{"Older story", "https://wrong.example/3"}, []string{"other.example/3"})
}

func TestUnusableLinksArePlainTitles(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	s.items = entry("Script", "javascript:alert(1)") + entry("Data", "data:text/html,x") + entry("Good", "HTTPS://x.example/1")
	river := pass(t, dir, fmt.Sprintf("url = %q", s.URL+"/feed"))
	wantShown(t, "links", river, []string{"Script", "Data", `"HTTPS://x.example/1"`}, []string{"ZgotmplZ", "alert(1)"})
}
