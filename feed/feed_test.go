package feed

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/mock"
)

const rssTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel>
<title>Test Feed</title>
<item>
  <title>First item</title>
  <link>%s/posts/one</link>
  <guid>guid-1</guid>
  <pubDate>%s</pubDate>
  <description>&lt;p&gt;Hello &lt;a href="/rel"&gt;relative&lt;/a&gt; world&lt;/p&gt;</description>
</item>
</channel></rss>`

// Dates are relative to now. Fixed ones would one day be past cache_retention.

// zonedAgo writes a date with its offset, which gofeed reads.
func zonedAgo(ago time.Duration) string {
	return time.Now().Add(-ago).Format(time.RFC1123Z)
}

// looseAgo writes a date without a zone, in UTC.
func looseAgo(ago time.Duration) string {
	return time.Now().UTC().Add(-ago).Format("Mon, 2 January 2006 15:04:05")
}

// rssBody returns a document with a fresh date.
func rssBody(base string) string {
	return fmt.Sprintf(rssTemplate, base, zonedAgo(time.Hour))
}

func testConfig() *firehose.Config {
	return &firehose.Config{
		Settings: firehose.Settings{
			CacheRetention: firehose.Duration(30 * 24 * time.Hour),
		},
		Fetch: firehose.FetchConfig{
			Concurrency: 2,
			Timeout:     firehose.Duration(5 * time.Second),
			UserAgent:   "firehose-test/0",
		},
	}
}

// harness wires a Fetcher to mocks that record upserts and feed updates.
type harness struct {
	fetcher *Fetcher
	mu      sync.Mutex
	upserts [][]*firehose.Item
	updates []firehose.FeedUpdate
}

// currentKey is the settings key of a feed already fetched under testConfig.
func currentKey(fd *firehose.Feed) string {
	return NewFetcher(testConfig(), nil, nil).settingsKey(fd)
}

func newHarness(t *testing.T, due []*firehose.Feed) *harness {
	t.Helper()
	h := &harness{}
	feeds := &mock.FeedService{
		FindFeedsFn: func(ctx context.Context, filter firehose.FeedFilter) ([]*firehose.Feed, error) {
			return due, nil
		},
		UpdateFeedFn: func(ctx context.Context, id int64, upd firehose.FeedUpdate) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.updates = append(h.updates, upd)
			return nil
		},
	}
	items := &mock.ItemService{
		UpsertItemsFn: func(ctx context.Context, items []*firehose.Item) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.upserts = append(h.upserts, items)
			return nil
		},
	}
	h.fetcher = NewFetcher(testConfig(), feeds, items)
	return h
}

func (h *harness) lastUpdate(t *testing.T) firehose.FeedUpdate {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.updates) == 0 {
		t.Fatal("no feed update recorded")
	}
	return h.updates[len(h.updates)-1]
}

func TestFetchParsesAndSanitizes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		_, _ = fmt.Fprint(w, rssBody("http://"+r.Host))
	}))
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(h.upserts) != 1 || len(h.upserts[0]) != 1 {
		t.Fatalf("want 1 upserted item, got %v", h.upserts)
	}
	it := h.upserts[0][0]

	if it.GUID != "guid-1" || it.Title != "First item" {
		t.Errorf("item basics wrong: %+v", it)
	}
	// Relative link resolved against the item's link host.
	if !strings.Contains(it.BodyHTML, srv.URL+"/rel") {
		t.Errorf("relative href not absolutized: %s", it.BodyHTML)
	}
	// rel=nofollow applied by policy.
	if !strings.Contains(it.BodyHTML, "nofollow") {
		t.Errorf("nofollow missing: %s", it.BodyHTML)
	}
	if it.WordCount < 3 {
		t.Errorf("word count: got %d", it.WordCount)
	}
	if it.FullContent {
		t.Error("description-only item must not claim full content")
	}

	upd := h.lastUpdate(t)
	if upd.ETag == nil || *upd.ETag != `"v1"` {
		t.Errorf("etag not captured: %v", upd.ETag)
	}
	if upd.FailCount == nil || *upd.FailCount != 0 {
		t.Error("fail count not reset on success")
	}
	if upd.LastSuccess == nil {
		t.Error("last success not stamped on parsed 200")
	}
	if upd.Title == nil || *upd.Title != "Test Feed" {
		t.Errorf("self-reported title not stored: %v", upd.Title)
	}
}

func TestConditionalGet304(t *testing.T) {
	var sawINM string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawINM = r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL, ETag: `"v1"`, FailCount: 2, SettingsKey: currentKey(&firehose.Feed{})}})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	if sawINM != `"v1"` {
		t.Errorf("If-None-Match not sent: %q", sawINM)
	}
	if len(h.upserts) != 0 {
		t.Errorf("304 must not upsert items: %v", h.upserts)
	}
	upd := h.lastUpdate(t)
	if upd.FailCount == nil || *upd.FailCount != 0 {
		t.Error("304 is a successful contact; fail count must reset")
	}
	if upd.LastSuccess != nil {
		t.Error("304 must not stamp LastSuccess (no items produced)")
	}
}

func TestPermanentRedirectPersisted(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/new", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/new", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, rssBody(srv.URL))
	})

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL + "/old"}})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	upd := h.lastUpdate(t)
	if upd.CanonicalURL == nil || *upd.CanonicalURL != srv.URL+"/new" {
		t.Errorf("permanent redirect not persisted: %v", upd.CanonicalURL)
	}
}

func TestTemporaryRedirectNotPersisted(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/new", http.StatusFound) // 302
	})
	mux.HandleFunc("/new", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, rssBody(srv.URL))
	})

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL + "/old"}})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if upd := h.lastUpdate(t); upd.CanonicalURL != nil {
		t.Errorf("temporary redirect must not persist URL: %v", *upd.CanonicalURL)
	}
}

func TestParseFailureSetsEPARSEAndBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "this is not a feed")
	}))
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL, FailCount: 1}})
	start := time.Now()
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	upd := h.lastUpdate(t)
	if upd.LastStatus == nil || *upd.LastStatus != firehose.EPARSE {
		t.Errorf("want EPARSE, got %v", upd.LastStatus)
	}
	if upd.FailCount == nil || *upd.FailCount != 2 {
		t.Errorf("fail count not incremented: %v", upd.FailCount)
	}
	// Second consecutive failure => 2h backoff.
	if upd.NextEarliest == nil || upd.NextEarliest.Before(start.Add(time.Hour)) {
		t.Errorf("backoff gate missing/short: %v", upd.NextEarliest)
	}
}

func TestNotFoundSetsENOTFOUND(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	_ = h.fetcher.Run(context.Background())
	upd := h.lastUpdate(t)
	if upd.LastStatus == nil || *upd.LastStatus != firehose.ENOTFOUND {
		t.Errorf("want ENOTFOUND, got %v", upd.LastStatus)
	}
}

// panicTransport panics during a fetch.
type panicTransport struct{}

func (panicTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("hostile feed handler")
}

func TestPanicIsolatedToFeed(t *testing.T) {
	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: "http://irrelevant.invalid/feed"}})
	h.fetcher.client.Transport = panicTransport{}

	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run must survive a per-feed panic: %v", err)
	}
	upd := h.lastUpdate(t)
	if upd.LastStatus == nil || *upd.LastStatus != firehose.EPANIC {
		t.Errorf("want EPANIC, got %v", upd.LastStatus)
	}
	if upd.NextEarliest == nil {
		t.Error("panicked feed must be backed off")
	}
}

func TestBackoffProgression(t *testing.T) {
	cases := []struct {
		fails int
		want  time.Duration
	}{
		{1, time.Hour}, {2, 2 * time.Hour}, {3, 4 * time.Hour},
		{6, 24 * time.Hour}, {10, 24 * time.Hour},
	}
	for _, c := range cases {
		if got := backoff(c.fails); got != c.want {
			t.Errorf("backoff(%d) = %v, want %v", c.fails, got, c.want)
		}
	}
}

func TestSanitize(t *testing.T) {
	raw := `<p style="color:red" onclick="evil()">Hi <a href="/x">go</a></p>` +
		`<script>alert(1)</script>` +
		`<img src="pic.jpg" class="wp-image">` +
		`<pre><code class="language-go">x := "don't touch"</code></pre>` +
		`<iframe src="https://tracker.example"></iframe>`

	clean, words := sanitize(raw, "https://blog.example/posts/1", nil)

	for _, banned := range []string{"style=", "onclick", "<script", "<iframe", "wp-image"} {
		if strings.Contains(clean, banned) {
			t.Errorf("%q survived sanitization: %s", banned, clean)
		}
	}
	if !strings.Contains(clean, `href="https://blog.example/x"`) {
		t.Errorf("relative href not absolutized: %s", clean)
	}
	if !strings.Contains(clean, `src="https://blog.example/posts/pic.jpg"`) {
		t.Errorf("relative img src not absolutized: %s", clean)
	}
	if !strings.Contains(clean, `loading="lazy"`) {
		t.Errorf("lazy loading not applied: %s", clean)
	}
	if !strings.Contains(clean, `class="language-go"`) {
		t.Errorf("declared-language class lost: %s", clean)
	}
	if !strings.Contains(clean, `x := &#34;don&#39;t touch&#34;`) && !strings.Contains(clean, `x := "don't touch"`) {
		t.Errorf("code content altered: %s", clean)
	}
	if words == 0 {
		t.Error("word count zero")
	}
}

func TestSanitizeEmptyAndGarbageBase(t *testing.T) {
	if clean, words := sanitize("", "https://x.example/", nil); clean != "" || words != 0 {
		t.Errorf("empty input: %q %d", clean, words)
	}
	// Links stay as they are, but the rest is still cleaned.
	clean, _ := sanitize(`<p onclick="x">hi <a href="/rel">r</a></p>`, "not a url", nil)
	if strings.Contains(clean, "onclick") {
		t.Errorf("sanitization must not depend on base URL: %s", clean)
	}
}

func TestStripSelectors(t *testing.T) {
	strip, err := compileStrip([]string{"div.sharedaddy", "p.boiler"})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	raw := `<p>keep me</p><div class="sharedaddy"><p>share junk</p></div><p class="boiler">subscribe!</p>`
	clean, _ := sanitize(raw, "https://x.example/a", strip)
	if strings.Contains(clean, "share junk") || strings.Contains(clean, "subscribe!") {
		t.Errorf("strip selectors not applied: %s", clean)
	}
	if !strings.Contains(clean, "keep me") {
		t.Errorf("kept content lost: %s", clean)
	}
	if _, err := compileStrip([]string{"div[unclosed"}); err == nil {
		t.Error("invalid selector must fail compilation")
	}
}

func TestNormalizeTypography(t *testing.T) {
	in := `<p>"Hello," she said -- it's a 'test'... done</p><pre><code>x = "raw" -- 'code'...</code></pre>`
	out := normalizeTypography(in)
	for _, want := range []string{
		"\u201cHello,\u201d", // curly doubles
		"\u2014",             // em dash
		"it\u2019s",          // apostrophe
		"\u2018test\u2019",   // curly singles
		"\u2026 done",        // ellipsis
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	// Code keeps its straight quotes, written as entities.
	if !strings.Contains(out, `x = &#34;raw&#34; -- &#39;code&#39;...`) {
		t.Errorf("typography leaked into code: %s", out)
	}
	if strings.Contains(out, "<pre><code>x = \u201c") {
		t.Errorf("curly quotes inside code: %s", out)
	}
}

func TestHighlightDeclaredLanguageOnly(t *testing.T) {
	declared := `<pre><code class="language-go">package main</code></pre>`
	out := highlight(declared, budget())
	if !strings.Contains(out, "chroma") || !strings.Contains(out, "<span") {
		t.Errorf("declared language not highlighted: %s", out)
	}

	plain := `<pre><code>mystery(); code--here</code></pre>`
	if got := highlight(plain, budget()); got != plain {
		t.Errorf("undeclared code must stay plain (never guess): %s", got)
	}

	unknown := `<pre><code class="language-nosuchlang">???</code></pre>`
	if got := highlight(unknown, budget()); strings.Contains(got, "<span") {
		t.Errorf("unknown declared language must stay plain: %s", got)
	}
}

func TestKeywordFilters(t *testing.T) {
	fd := &firehose.Feed{Exclude: []string{"sponsored"}}
	if !skipByFilters(fd, "A Sponsored Post", "<p>buy things</p>", "", "") {
		t.Error("exclude keyword not applied to title")
	}
	if skipByFilters(fd, "Real News", "<p>content</p>", "", "") {
		t.Error("clean item wrongly excluded")
	}
	fd2 := &firehose.Feed{Include: []string{"wildfire"}}
	if skipByFilters(fd2, "Wildfire update", "<p>evacuation alert</p>", "", "") {
		t.Error("include match wrongly skipped")
	}
	if !skipByFilters(fd2, "Sports scores", "<p>hockey</p>", "", "") {
		t.Error("non-matching item must be skipped when include is set")
	}
}

func TestProbeSuccessWithRedirect(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "" {
			t.Error("probe must send an Accept header")
		}
		http.Redirect(w, r, srv.URL+"/feed", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/feed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"p1"`)
		_, _ = fmt.Fprint(w, rssBody(srv.URL))
	})

	p, err := RunProbe(context.Background(), firehose.DefaultFetchConfig(), ProbeRequest{URL: srv.URL + "/old"})
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(p.Hops) != 1 || p.Hops[0].Status != 301 {
		t.Errorf("redirect chain not recorded: %+v", p.Hops)
	}
	if p.FinalURL != srv.URL+"/feed" || p.Status != 200 || p.ETag != `"p1"` {
		t.Errorf("probe basics wrong: %+v", p)
	}
	if p.ItemCount != 1 || p.First == nil || p.First.GUID != "guid-1" {
		t.Errorf("first-item analysis wrong: %+v", p.First)
	}
	if p.First.FullContent {
		t.Error("description-only item must probe as teaser")
	}
}

func TestProbeParseFailureCapturesSnippet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "<html><body>Access Denied by SomeCDN</body></html>")
	}))
	defer srv.Close()

	p, err := RunProbe(context.Background(), firehose.DefaultFetchConfig(), ProbeRequest{URL: srv.URL})
	if firehose.ErrorCode(err) != firehose.EPARSE {
		t.Fatalf("want EPARSE, got %v", err)
	}
	if !strings.Contains(p.BodySnippet, "Access Denied") {
		t.Errorf("block-page snippet not captured: %q", p.BodySnippet)
	}
}

// Even a server that offers HTTP/2 must get HTTP/1.1. See newHTTPClient.
func TestClientSpeaksHTTP1Only(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	client := newHTTPClient(firehose.DefaultFetchConfig())
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("transport type changed; update test")
	}
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // test cert only

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "HTTP/1.1" || resp.Proto != "HTTP/1.1" {
		t.Errorf("client negotiated %s / server saw %s; want HTTP/1.1", resp.Proto, body)
	}
}

// The cache doesn't hold filters or request overrides, so Run must add them from
// the config. This was once a bug.
func TestConfigOverlayReachesFetcher(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title>
<item><title>Sponsored garbage</title><link>http://%s/x</link><guid>s1</guid></item>
<item><title>Real item</title><link>http://%s/y</link><guid>r1</guid></item>
</channel></rss>`, r.Host, r.Host)
	}))
	defer srv.Close()

	// As the cache returns it.
	bare := &firehose.Feed{ID: 1, URL: srv.URL}
	h := newHarness(t, []*firehose.Feed{bare})
	// The config has the overrides.
	h.fetcher.cfg.Feeds = []firehose.FeedConf{{
		URL:       srv.URL,
		Exclude:   []string{"sponsored"},
		UserAgent: "special-agent/9",
	}}
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if gotUA != "special-agent/9" {
		t.Errorf("per-feed UA override not applied: %q", gotUA)
	}
	if len(h.upserts) != 1 || len(h.upserts[0]) != 1 || h.upserts[0][0].GUID != "r1" {
		t.Errorf("config exclude not applied to DB-sourced feed: %+v", h.upserts)
	}
}

func TestAcceptLanguageSent(t *testing.T) {
	var gotAL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAL = r.Header.Get("Accept-Language")
		_, _ = fmt.Fprint(w, rssBody("http://"+r.Host))
	}))
	defer srv.Close()
	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	h.fetcher.cfg.Fetch.AcceptLanguage = "en-CA"
	_ = h.fetcher.Run(context.Background())
	if gotAL != "en-CA" {
		t.Errorf("Accept-Language not sent: %q", gotAL)
	}
}

func TestForceIgnoresBackoffGate(t *testing.T) {
	for _, force := range []bool{false, true} {
		var gotFilter firehose.FeedFilter
		h := newHarness(t, nil)
		feeds := h.fetcher.feeds.(*mock.FeedService)
		inner := feeds.FindFeedsFn
		feeds.FindFeedsFn = func(ctx context.Context, f firehose.FeedFilter) ([]*firehose.Feed, error) {
			gotFilter = f
			return inner(ctx, f)
		}
		h.fetcher.Force = force
		if err := h.fetcher.Run(context.Background()); err != nil {
			t.Fatalf("run: %v", err)
		}
		if gotFilter.DueOnly != !force {
			t.Errorf("force=%v: DueOnly=%v, want %v", force, gotFilter.DueOnly, !force)
		}
	}
}

// A feed whose entries are all too old was fetched, but brought nothing.
func TestFetchAllItemsAgedOutDoesNotStampLastSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel>
<title>Ancient Ministry</title>
<item><guid>old-1</guid><title>Long ago</title><link>https://x.example/old</link>
<pubDate>Tue, 09 Jun 2020 14:30:00 -0700</pubDate><description>ancient</description></item>
</channel></rss>`)
	}))
	defer srv.Close()

	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(h.updates) != 1 {
		t.Fatalf("want 1 update, got %d", len(h.updates))
	}
	upd := h.updates[0]
	if upd.LastFetched == nil {
		t.Error("fetch happened; LastFetched must stamp")
	}
	if upd.LastSuccess != nil {
		t.Error("no storable items; LastSuccess must NOT stamp")
	}
	if len(h.upserts) != 0 {
		t.Errorf("nothing should be stored, got %v", h.upserts)
	}
}

// firehose test must send what a fetch sends, or it proves nothing.
func TestProbeSendsFetcherHeaders(t *testing.T) {
	type got struct{ ua, accept, al string }
	capture := func(r *http.Request) got {
		return got{r.Header.Get("User-Agent"), r.Header.Get("Accept"), r.Header.Get("Accept-Language")}
	}
	var probeGot, fetchGot got
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/probe" {
			probeGot = capture(r)
		} else {
			fetchGot = capture(r)
		}
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title></channel></rss>`)
	}))
	defer srv.Close()

	cfg := testConfig()
	cfg.Fetch.AcceptLanguage = "en"
	if _, err := RunProbe(context.Background(), cfg.Fetch, ProbeRequest{URL: srv.URL + "/probe"}); err != nil {
		t.Fatalf("probe: %v", err)
	}
	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL + "/fetch"}})
	h.fetcher.cfg.Fetch.AcceptLanguage = "en"
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if probeGot != fetchGot {
		t.Errorf("probe headers diverge from fetcher: probe=%+v fetch=%+v", probeGot, fetchGot)
	}
	if probeGot.accept == "" || probeGot.al == "" {
		t.Errorf("politeness headers missing: %+v", probeGot)
	}
}

func TestProbeChainPermanentVerdict(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/perm", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/final", http.StatusPermanentRedirect)
	})
	mux.HandleFunc("/temp", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/final", http.StatusFound)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title></channel></rss>`)
	})

	cfg := testConfig()
	p, err := RunProbe(context.Background(), cfg.Fetch, ProbeRequest{URL: srv.URL + "/perm"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.ChainPermanent {
		t.Error("308 chain must report ChainPermanent")
	}
	p, err = RunProbe(context.Background(), cfg.Fetch, ProbeRequest{URL: srv.URL + "/temp"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ChainPermanent {
		t.Error("302 chain must not report ChainPermanent")
	}
	p, err = RunProbe(context.Background(), cfg.Fetch, ProbeRequest{URL: srv.URL + "/final"})
	if err != nil {
		t.Fatal(err)
	}
	if p.ChainPermanent {
		t.Error("no redirects must not report ChainPermanent")
	}
}

// One log line per failed feed, none for the others.
func TestRunLogsFetchFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title></channel></rss>`)
	}))
	defer srv.Close()

	feeds := []*firehose.Feed{
		{ID: 1, URL: srv.URL + "/bad"},
		{ID: 2, URL: srv.URL + "/good"},
	}
	h := newHarness(t, feeds)
	var buf strings.Builder
	h.fetcher.Log = &buf
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, srv.URL+"/bad") || !strings.Contains(out, "HTTP 500") {
		t.Errorf("failure not logged with URL and message: %q", out)
	}
	if strings.Contains(out, "/good") {
		t.Errorf("success wrongly logged: %q", out)
	}
}

func TestPrivateHeadersStayOnSite(t *testing.T) {
	headers := map[string]string{"authorization": "Bearer S", "Cookie": "s=S", "x-api-key": "K", "accept-language": "fr"}
	for target, want := range map[string]bool{
		"https://a.example/new":     true,
		"https://cdn.a.example/new": true,
		"https://other.example/new": false,
		"https://nota.example/new":  false,
	} {
		fd := &firehose.Feed{URL: "https://a.example/feed", CanonicalURL: target, Headers: headers}
		req, err := buildFeedRequest(context.Background(), firehose.FetchConfig{}, fd)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Authorization", "Cookie", "X-Api-Key"} {
			if got := req.Header.Get(name) != ""; got != want {
				t.Errorf("%s: %s sent: %v", target, name, got)
			}
		}
		if req.Header.Get("Accept-Language") != "fr" {
			t.Errorf("%s: headers %v", target, req.Header)
		}
	}
}

func TestNoCredentialsInLog(t *testing.T) {
	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: "http://TOKEN123@127.0.0.1:1/feed"}})
	var log strings.Builder
	h.fetcher.Log = &log
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "TOKEN123") {
		t.Errorf("log: %s", log.String())
	}
}

func TestDeadRedirectTarget(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>T</title><item><guid>1</guid></item></channel></rss>`))
	})
	bad := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	gone := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	run := func(origin, target http.Handler) *firehose.Feed {
		o, tg := httptest.NewServer(origin), httptest.NewServer(target)
		defer o.Close()
		defer tg.Close()
		f := NewFetcher(testConfig(), nil, nil)
		fd := &firehose.Feed{URL: o.URL, CanonicalURL: tg.URL}
		for range 8 {
			u := f.fetchOne(context.Background(), fd).upd
			if u.FailCount != nil {
				fd.FailCount = *u.FailCount
			}
			if u.CanonicalURL != nil {
				fd.CanonicalURL = *u.CanonicalURL
			}
		}
		return fd
	}
	if fd := run(ok, bad); fd.CanonicalURL != "" || fd.FailCount != 0 {
		t.Errorf("working configured URL not taken up: %d fails, target %q", fd.FailCount, fd.CanonicalURL)
	}
	// Both failing (an outage at the new address, old one retired): keep it.
	for name, origin := range map[string]http.Handler{"403": bad, "404": gone} {
		if fd := run(origin, bad); fd.CanonicalURL == "" {
			t.Errorf("origin %s: target forgotten", name)
		}
	}
}

func TestStalledBodyIsTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<rss version="2.0"><channel>`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	cfg := testConfig()
	cfg.Fetch.Timeout = firehose.Duration(300 * time.Millisecond)
	res := NewFetcher(cfg, nil, nil).fetchOne(context.Background(), &firehose.Feed{URL: srv.URL})
	if *res.upd.LastStatus != firehose.ETIMEOUT {
		t.Errorf("status %q: %v", *res.upd.LastStatus, res.err)
	}
}

func TestQuotesAcrossElements(t *testing.T) {
	for in, want := range map[string]string{
		`<p>"<em>great</em>" now</p>`:     "<p>\u201c<em>great</em>\u201d now</p>",
		`<p><em>Go</em>'s</p>`:            "<p><em>Go</em>\u2019s</p>",
		`<p><code>x</code>'s</p>`:         "<p><code>x</code>\u2019s</p>",
		`<p>a</p><p>"b"</p>`:              "<p>a</p><p>\u201cb\u201d</p>",
		`<p>a<br>"b"</p>`:                 "<p>a<br>\u201cb\u201d</p>",
		`<p>"<em>'x'</em>"</p>`:           "<p>\u201c<em>\u2018x\u2019</em>\u201d</p>",
		`<ul><li>a</li><li>'b'</li></ul>`: "<ul><li>a</li><li>\u2018b\u2019</li></ul>",
		`<p>"'a' b"</p>`:                  "<p>\u201c\u2018a\u2019 b\u201d</p>",
		`<p>'"a" b'</p>`:                  "<p>\u2018\u201ca\u201d b\u2019</p>",
		`<p>"a 'b'"</p>`:                  "<p>\u201ca \u2018b\u2019\u201d</p>",
		`<p>"" don't ("c")</p>`:           "<p>\u201c\u201d don\u2019t (\u201cc\u201d)</p>",
	} {
		if got := normalizeTypography(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestHighlightKeepsEverything(t *testing.T) {
	for _, in := range []string{
		`<pre><code class="language-go">first()</code>
<code class="language-go">second()</code></pre>`,
		`<pre>first <code class="language-go">x()</code> second</pre>`,
	} {
		if got := highlight(in, budget()); !strings.Contains(got, "first") || !strings.Contains(got, "second") {
			t.Errorf("lost text: %q", got)
		}
	}
	if got := textContent(highlight(`<pre><code class="language-go">a<br>b</code></pre>`, budget())); !strings.Contains(got, "\n") {
		t.Errorf("line break lost: %q", got)
	}
}

func TestHostLockIgnoresCase(t *testing.T) {
	f := NewFetcher(firehose.DefaultConfig(), nil, nil)
	f.cfg.Fetch.PerHostSerial = true
	f.lockHost("https://Example.com/a")()
	f.lockHost("https://example.com/b")()
	n := 0
	f.hostLocks.Range(func(_, _ any) bool { n++; return true })
	if n != 1 {
		t.Errorf("%d locks for one host", n)
	}
}

func TestQuotesAfterEllipsis(t *testing.T) {
	for in, want := range map[string]string{
		`he shouted..."stop!"`:    "he shouted…“stop!”",
		`he shouted...'stop!'`:    "he shouted…‘stop!’",
		`"hello..." she said`:     "“hello…” she said",
		`"hello..."`:              "“hello…”",
		`("hello...")`:            "(“hello…”)",
		`"so <em>long...</em>" x`: "“so <em>long…</em>” x",
	} {
		if got := normalizeTypography(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// net/http compares only the hosts when it passes a login on.
func TestLoginStaysOnHTTPS(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer S", "Cookie": "s=S", "X-Api-Key": "K", "Accept-Language": "fr"}
	for _, c := range []struct {
		from, to string
		want     bool
	}{
		{"https://a.example/f", "http://a.example/f", false},
		{"http://a.example/f", "http://a.example/g", true},
		{"http://a.example/f", "https://a.example/f", true},
	} {
		fd := &firehose.Feed{URL: c.from, CanonicalURL: c.to, Headers: headers}
		req, err := buildFeedRequest(context.Background(), firehose.FetchConfig{}, fd)
		if err != nil {
			t.Fatal(err)
		}
		if got := req.Header.Get("Authorization") != ""; got != c.want {
			t.Errorf("remembered %s to %s: login sent %v", c.from, c.to, got)
		}
	}

	var got http.Header
	plain := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header }))
	defer plain.Close()
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, srv.URL+"/next", http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") == "" || r.Header.Get("X-Api-Key") == "" {
			t.Error("the login didn't follow an HTTPS redirect")
		}
		http.Redirect(w, r, plain.URL+"/f", http.StatusMovedPermanently)
	}))
	defer srv.Close()
	fd := &firehose.Feed{URL: srv.URL + "/start", Headers: headers}
	req, err := buildFeedRequest(context.Background(), firehose.FetchConfig{}, fd)
	if err != nil {
		t.Fatal(err)
	}
	resp, _, err := doFollow(srv.Client(), req, fd)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got.Get("Authorization") != "" || got.Get("Cookie") != "" || got.Get("X-Api-Key") != "" || got.Get("Accept-Language") != "fr" {
		t.Errorf("sent over plain HTTP: %v", got)
	}
}
