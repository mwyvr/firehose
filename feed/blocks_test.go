package feed

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

func TestSanitizeKeepsBlocksApart(t *testing.T) {
	for in, want := range map[string]string{
		`<div>One.</div><div>Two.</div>`:                           `<p>One.</p><p>Two.</p>`,
		`<h2>Heading</h2>Text`:                                     `<h3>Heading</h3>Text`,
		`<div>a <b>b</b><p>c</p>d</div>`:                           `<p>a <b>b</b></p><p>c</p><p>d</p>`,
		`<div><div>One</div><div>Two</div></div>`:                  `<p>One</p><p>Two</p>`,
		`<ul><li><div>One</div></li></ul>`:                         `<ul><li>One</li></ul>`,
		`<ul><li><div>One</div><div>Two</div></li></ul>`:           `<ul><li><p>One</p><p>Two</p></li></ul>`,
		`<div><script>x</script> <br></div><div><p>a</p></div>`:    ` <br><p>a</p>`,
		`<pre><div>a</div></pre>`:                                  `<pre>a</pre>`,
		`<a href="https://x.example/"><div>a</div></a><div></div>`: `<a href="https://x.example/" rel="nofollow"><p>a</p></a>`,
	} {
		if got, _ := sanitize(in, "https://x.example/", nil); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestSanitizeTooDeep(t *testing.T) {
	raw := strings.Repeat("<blockquote>", 600) + "<p>One &lt;b&gt;</p><p>Two</p><script>x</script>"
	got, words := sanitize(raw, "https://x.example/", nil)
	if got != "<p>One &lt;b&gt; Two</p>" || words != 3 {
		t.Errorf("%d words: %.200s", words, got)
	}
}

func TestSanitizeSpaceInAddress(t *testing.T) {
	got, _ := sanitize(`<img src="https://x.example/a b.jpg"><a href=" https://x.example/c d ">c</a>`, "https://x.example/", nil)
	if !strings.Contains(got, `src="https://x.example/a%20b.jpg"`) || !strings.Contains(got, `href="https://x.example/c%20d"`) {
		t.Error(got)
	}
}

// itemsOf runs a document through the parser and conversion of a real fetch.
func itemsOf(t *testing.T, items string, strip ...string) []*firehose.Item {
	t.Helper()
	parsed, err := newParser().ParseString(`<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel>` + items + `</channel></rss>`)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := compileStrip(strip)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := NewFetcher(testConfig(), nil, nil).convert(&firehose.Feed{}, "https://x.example/", parsed, time.Now(), groups)
	return got
}

func TestTitleEntities(t *testing.T) {
	got := itemsOf(t, `<item><guid>1</guid><title><![CDATA[Q &#038; A&#8217;s]]></title></item><item><guid>2</guid><title>AT&amp;T &lt;3</title></item>`)
	if len(got) != 2 || got[0].Title != "Q & A’s" || got[1].Title != "AT&T <3" {
		t.Errorf("%+v", got)
	}
}

func TestStrippedImageIsNoLead(t *testing.T) {
	ad := `<![CDATA[<p class="ad"><img src="https://x.example/ad.png"></p>text]]>`
	if got := itemsOf(t, `<item><guid>1</guid><description>`+ad+`</description></item>`, ".ad"); got[0].LeadImage != "" {
		t.Errorf("got %q", got[0].LeadImage)
	}
	// An image only in the summary still counts.
	got := itemsOf(t, `<item><guid>1</guid><content:encoded>text</content:encoded><description><![CDATA[<img src="/a.png">]]></description></item>`)
	if got[0].LeadImage != "https://x.example/a.png" {
		t.Errorf("got %q", got[0].LeadImage)
	}
}

func TestRepeatedGUIDKeepsNewest(t *testing.T) {
	entry := func(title string, age time.Duration) string {
		return fmt.Sprintf(`<item><guid>g</guid><title>%s</title><pubDate>%s</pubDate></item>`, title, zonedAgo(age))
	}
	recent, old := entry("new", time.Hour), entry("old", 5*time.Hour)
	for _, doc := range []string{recent + old, old + recent} {
		if got := itemsOf(t, doc); len(got) != 1 || got[0].Title != "new" {
			t.Errorf("%d items, first %q", len(got), got[0].Title)
		}
	}
}

func TestRetentionChangeRefetches(t *testing.T) {
	cfg := testConfig()
	before := NewFetcher(cfg, nil, nil).settingsKey(&firehose.Feed{})
	cfg.Settings.CacheRetention *= 2
	after := NewFetcher(cfg, nil, nil).settingsKey(&firehose.Feed{})
	if before == after || replacesItems(before, after) {
		t.Errorf("%s -> %s", before, after)
	}
}

func budget() *time.Duration {
	d := highlightBudget
	return &d
}

func TestHighlightBudget(t *testing.T) {
	slow := `<pre><code class="language-yaml">` + strings.Repeat("&#39;", 64<<10) + `</code></pre>`
	left := 50 * time.Millisecond
	start := time.Now()
	if got := highlight(slow+slow, &left); strings.Contains(got, "<span") {
		t.Error("cut-off block was used")
	}
	if took := time.Since(start); left > 0 || took > 10*time.Second {
		t.Errorf("took %v, %v left", took, left)
	}
}
