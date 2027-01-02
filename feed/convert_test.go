package feed

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

func TestAbsoluteLink(t *testing.T) {
	const feedURL = "https://feed.example/dir/feed.xml"
	cases := []struct{ link, feedURL, want string }{
		{"/posts/one", feedURL, "https://feed.example/posts/one"},
		{"one", feedURL, "https://feed.example/dir/one"},
		{"?p=1", feedURL, "https://feed.example/dir/feed.xml?p=1"},
		{"//cdn.example/x", feedURL, "https://cdn.example/x"},
		{"https://other.example/x", feedURL, "https://other.example/x"},
		{"", feedURL, ""},
		{"http://bad host/", feedURL, "http://bad host/"},
		{"/posts/one", "file:///tmp/feed.xml", "/posts/one"},
	}
	for _, tc := range cases {
		if got := absoluteLink(tc.link, tc.feedURL); got != tc.want {
			t.Errorf("absoluteLink(%q, %q) = %q, want %q", tc.link, tc.feedURL, got, tc.want)
		}
	}
}

// A relative item link is absolutized against the address the feed was fetched
// from, and so are the body links under it.
func TestRelativeItemLink(t *testing.T) {
	now := time.Now()
	parsed := &gofeed.Feed{Items: []*gofeed.Item{{
		GUID: "1", Title: "One", Link: "/posts/one", PublishedParsed: &now,
		Description: `<p><a href="two">next</a></p>`,
		Enclosures:  []*gofeed.Enclosure{{URL: "pic.jpg", Type: "image/jpeg"}},
	}}}
	f := NewFetcher(testConfig(), nil, nil)
	items, _ := f.convert(&firehose.Feed{}, "https://feed.example/feed.xml", parsed, now, nil)
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d", len(items))
	}
	if items[0].URL != "https://feed.example/posts/one" {
		t.Errorf("item url = %q", items[0].URL)
	}
	if items[0].LeadImage != "https://feed.example/posts/pic.jpg" {
		t.Errorf("lead image = %q", items[0].LeadImage)
	}
	if !strings.Contains(items[0].BodyHTML, `href="https://feed.example/posts/two"`) {
		t.Errorf("body = %q", items[0].BodyHTML)
	}
}

// A story's own links and images must survive an item link that can't serve as
// their base.
func TestUnusableItemLinkKeepsBody(t *testing.T) {
	for _, c := range []struct{ link, stored, next string }{
		{"https://a.example/x/100%-off", "https://a.example/x/100%25-off", "https://a.example/x/next"},
		{"/x/100%-off", "https://x.example/x/100%25-off", "https://x.example/x/next"},
		{"https://a.example/x/50%25-off", "https://a.example/x/50%25-off", "https://a.example/x/next"},
		{"mailto:a@x.example", "mailto:a@x.example", "https://x.example/next"},
		{"http://a b.example/x", "http://a b.example/x", "https://x.example/next"},
		{"http:///x", "http:///x", "https://x.example/next"},
	} {
		entry := `<item><guid>1</guid><link>` + c.link + `</link><description><![CDATA[<a href="next">n</a><img src="/p.png">]]></description></item>`
		got := itemsOf(t, entry)[0]
		if got.URL != c.stored {
			t.Errorf("%s: url = %q", c.link, got.URL)
		}
		if !strings.Contains(got.BodyHTML, `href="`+c.next+`"`) || !strings.HasSuffix(got.LeadImage, ".example/p.png") {
			t.Errorf("%s: lead %q, body %s", c.link, got.LeadImage, got.BodyHTML)
		}
		p := &Probe{}
		if _, err := analyzeProbeBody(p, []byte(`<rss version="2.0"><channel>`+entry+`</channel></rss>`), "https://x.example/f", ProbeRequest{}); err != nil {
			t.Fatal(err)
		}
		if p.First.Link != got.URL || p.First.LeadImage != got.LeadImage {
			t.Errorf("%s: firehose test reports link %q, lead %q", c.link, p.First.Link, p.First.LeadImage)
		}
	}
}

// A login in a story's addresses must not be published.
func TestLoginsDropped(t *testing.T) {
	got := itemsOf(t, `<item><guid>1</guid><link>https://me:secret@a.example/x/@me</link><description><![CDATA[`+
		`<a href="next">n</a><a href="https://me:secret@b.example/@me?to=c@d.example">b</a><a href="//me@c.example/">c</a>`+
		`<a href="mailto:me@d.example">d</a><img src="https://me:secret@e.example/p.png">]]></description></item>`+
		`<item><guid>2</guid><link>https://a.example/</link><enclosure url="https://me:secret@e.example/q.png" type="image/png" length="1"/></item>`+
		`<item><guid>3</guid><link>https://me:50%@a.example/y</link></item>`)
	if got[0].URL != "https://a.example/x/@me" || got[2].URL != "https://a.example/y" {
		t.Errorf("links %q, %q", got[0].URL, got[2].URL)
	}
	if got[0].LeadImage != "https://e.example/p.png" || got[1].LeadImage != "https://e.example/q.png" {
		t.Errorf("lead images %q, %q", got[0].LeadImage, got[1].LeadImage)
	}
	for _, want := range []string{"https://a.example/x/next", "https://b.example/@me?to=c@d.example", "https://c.example/"} {
		if !strings.Contains(got[0].BodyHTML, `href="`+want+`"`) {
			t.Errorf("no %s in %s", want, got[0].BodyHTML)
		}
	}
}

func TestSnippetCutsOnCharacterBoundary(t *testing.T) {
	got := snippet([]byte("x" + strings.Repeat("é", snippetLen)))
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "é\u2026") {
		t.Errorf("bad cut: %q", got[len(got)-8:])
	}
}

// firehose test must report what a fetch would store.
func TestProbeRelativeItemLink(t *testing.T) {
	body := `<rss version="2.0"><channel><title>T</title><item><title>One</title><link>/posts/one</link>
<description>&lt;img src="pic.png"&gt;</description></item></channel></rss>`
	p := &Probe{}
	if _, err := analyzeProbeBody(p, []byte(body), "https://feed.example/feed.xml", ProbeRequest{}); err != nil {
		t.Fatal(err)
	}
	if p.First.Link != "https://feed.example/posts/one" || p.First.LeadImage != "https://feed.example/posts/pic.png" {
		t.Errorf("link %q, lead image %q", p.First.Link, p.First.LeadImage)
	}
}

func TestLeadImageSources(t *testing.T) {
	for _, x := range []string{`<media:thumbnail url="https://x.example/i.jpg"/>`, `<enclosure url="https://x.example/i.jpg" type="image/jpeg" length="1"/>`} {
		body := `<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/"><channel><item><guid>1</guid>` + x + `</item></channel></rss>`
		parsed, err := gofeed.NewParser().ParseString(body)
		if err != nil {
			t.Fatal(err)
		}
		p := &Probe{}
		if _, err := analyzeProbeBody(p, []byte(body), "https://x.example/f", ProbeRequest{}); err != nil {
			t.Fatal(err)
		}
		if got := leadImage(parsed.Items[0], "", "", "https://x.example/"); got == "" || p.First.LeadImage != got {
			t.Errorf("%s: fetch %q, test %q", x, got, p.First.LeadImage)
		}
	}
}

func TestLeadImageSkipsUnusable(t *testing.T) {
	entry := &gofeed.Item{Image: &gofeed.Image{URL: "/last.jpg"}}
	for _, u := range []string{"", " ", "javascript:alert(1)", "data:image/svg+xml,x", "file:///etc/passwd"} {
		entry.Enclosures = append(entry.Enclosures, &gofeed.Enclosure{URL: u, Type: "image/png"})
	}
	if got := leadImage(entry, "", "", "https://x.example/story"); got != "https://x.example/last.jpg" {
		t.Errorf("got %q", got)
	}
	entry.Image.URL = "/5%.jpg"
	if got := leadImage(entry, "", "", "https://x.example/story"); got != "https://x.example/5%25.jpg" {
		t.Errorf("stray percent: got %q", got)
	}
	entry.Enclosures = append(entry.Enclosures, &gofeed.Enclosure{URL: "HTTPS://x.example/a.jpg", Type: "IMAGE/JPEG"})
	if got := leadImage(entry, "", "", "https://x.example/story"); got != "HTTPS://x.example/a.jpg" {
		t.Errorf("upper case: got %q", got)
	}
}

func TestBlankContentFallsBackToSummary(t *testing.T) {
	for _, blank := range []string{
		" ", "&nbsp;", "<p> </p>", "<script>track()</script>", "<style>p{}</style>", `<img src="">`,
		`<p><img src="https://t.example/p.gif" width="1" height="1"></p>`,
	} {
		items := `<item><guid>1</guid><description>useful</description><content:encoded><![CDATA[` + blank + `]]></content:encoded></item>`
		if got := itemsOf(t, items)[0]; got.BodyHTML != "useful" || got.FullContent {
			t.Errorf("%q: body %q, full %v", blank, got.BodyHTML, got.FullContent)
		}
	}
	got := itemsOf(t, `<item><guid>1</guid><description>d</description><content:encoded><![CDATA[<img src="/a.png">]]></content:encoded></item>`)[0]
	if !got.FullContent {
		t.Error("an image alone is content")
	}
}

func TestStrippedFullTextFallsBackToSummary(t *testing.T) {
	const entry = `<item><guid>1</guid><description>one two</description><content:encoded><![CDATA[<div class="x">gone</div>]]></content:encoded></item>`
	got := itemsOf(t, entry, ".x")[0]
	if got.FullContent || !strings.Contains(got.BodyHTML, "one two") || got.SummaryHTML != "" || got.WordCount != 2 {
		t.Errorf("%+v", got)
	}
	if got := itemsOf(t, entry)[0]; !got.FullContent || !strings.Contains(got.BodyHTML, "gone") {
		t.Errorf("nothing stripped: %+v", got)
	}
}
