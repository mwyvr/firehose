package feed

import (
	"strings"
	"testing"
	"time"
)

func TestBestCopyOfEntryStays(t *testing.T) {
	at := time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC1123Z)
	dated := `<item><guid>1</guid><title>dated</title><pubDate>` + at + `</pubDate><description>teaser</description></item>`
	full := `<item><guid>1</guid><title>full</title><pubDate>` + at + `</pubDate><description>teaser</description><content:encoded>story</content:encoded></item>`
	undated := `<item><guid>1</guid><title>undated</title><description>teaser</description></item>`
	for _, tt := range []struct{ items, want string }{
		{dated + full, "full"},
		{full + dated, "full"},
		{dated + undated, "dated"},
		{undated + dated, "dated"},
	} {
		if got := itemsOf(t, tt.items); len(got) != 1 || got[0].Title != tt.want {
			t.Errorf("want %q, got %d: %q", tt.want, len(got), got[0].Title)
		}
	}
}

func TestDataImages(t *testing.T) {
	const img = `<img src="data:image/png;base64,AAAA" alt="pic">`
	if got, _ := sanitize("<p>Hi "+img+"</p>", "https://x.example/", nil); got != "<p>Hi </p>" {
		t.Errorf("got %q", got)
	}
	got := itemsOf(t, `<item><guid>1</guid><description>the words</description><content:encoded><![CDATA[`+img+`]]></content:encoded></item>`)
	if got[0].BodyHTML != "the words" || got[0].FullContent {
		t.Errorf("an unusable image hid the description: %+v", got[0])
	}
}

func TestBlocksInFigure(t *testing.T) {
	for in, want := range map[string]string{
		`<figure><div>One</div><div>Two</div></figure>`:                                                          `<figure><p>One</p><p>Two</p></figure>`,
		`<figure><div><div><img src="https://x.example/a.png"></div></div><figcaption>Cap</figcaption></figure>`: `<figure><img src="https://x.example/a.png" loading="lazy"><figcaption>Cap</figcaption></figure>`,
		`<figure><h1>Head</h1>text</figure>`:                                                                     `<figure><h3>Head</h3>text</figure>`,
	} {
		if got, _ := sanitize(in, "https://x.example/", nil); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestHighlightKeepsLinksAndImages(t *testing.T) {
	for in, plain := range map[string]bool{
		`x := 1 <a href="https://x.example/">docs</a>`:       true,
		`x := 1 <b><img src="https://x.example/a.png"/></b>`: true,
		`<a href="https://x.example/#l1"></a>x := 1`:         false, // a line anchor
	} {
		in = `<pre><code class="language-go">` + in + `</code></pre>`
		if got := highlight(in, budget()); strings.Contains(got, "<span") == plain {
			t.Errorf("plain should be %v: %s", plain, got)
		}
	}
}

func TestHighlightSkipsHugeBlocks(t *testing.T) {
	left := budget()
	start := *left
	highlight(`<pre><code class="language-markdown">`+strings.Repeat("' ", 1<<20)+`</code></pre>`, left)
	if spent := start - *left; spent > 0 {
		t.Errorf("spent %v on it", spent)
	}
}

func TestProbeRejectsDatesAsFetchDoes(t *testing.T) {
	next := time.Now().AddDate(1, 0, 0).Format(time.RFC1123Z)
	p, err := analyzeProbeBody(&Probe{}, []byte(`<rss version="2.0"><channel><item><title>t</title><pubDate>`+next+`</pubDate></item></channel></rss>`), "https://x.example/", ProbeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if p.DatesUnparsed != 1 || p.DatesFeed != 0 || p.First.PublishedTier != DateNone || p.First.PublishedRaw != next {
		t.Errorf("%+v, first %+v", p, p.First)
	}
}
