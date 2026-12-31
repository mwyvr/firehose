package feed

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

func TestLargeJSONFeed(t *testing.T) {
	doc := `{"version":"https://jsonfeed.org/version/1.1","title":"T","items":[{"id":"1","url":"https://x.example/a","title":"A","content_html":"<p>` +
		strings.Repeat("word ", 3000) + `</p>"}]}`
	for _, prefix := range []string{"", "\ufeff", "\r\n\t "} {
		parsed, err := parseFeed(strings.NewReader(prefix + doc))
		if err != nil {
			t.Errorf("after %q: %v", prefix, err)
			continue
		}
		if parsed.FeedType != "json" || len(parsed.Items) != 1 || parsed.Items[0].Title != "A" {
			t.Errorf("after %q: %s feed of %d", prefix, parsed.FeedType, len(parsed.Items))
		}
	}
	if _, err := parseFeed(strings.NewReader(doc[:9000])); err == nil || errors.Is(err, gofeed.ErrFeedTypeNotDetected) {
		t.Errorf("cut off: %v", err)
	}
	if _, err := parseFeed(strings.NewReader(`{"error":"gone"}`)); !errors.Is(err, gofeed.ErrFeedTypeNotDetected) {
		t.Errorf("other JSON: %v", err)
	}
}

func TestLinkFromGUID(t *testing.T) {
	for _, x := range []struct{ item, want string }{
		{`<guid>https://x.example/a</guid>`, "https://x.example/a"},
		{`<guid isPermaLink="true"> https://x.example/a </guid>`, "https://x.example/a"},
		{`<link> </link><guid>https://x.example/a</guid>`, "https://x.example/a"},
		{`<guid isPermaLink="false">https://x.example/a</guid>`, ""},
		{`<guid>285947</guid>`, ""},
		{`<guid>urn:x:1</guid>`, ""},
		{`<link>https://x.example/b</link><guid>https://x.example/a</guid>`, "https://x.example/b"},
	} {
		parsed, err := parseFeed(strings.NewReader(`<rss version="2.0"><channel><title>t</title><item><title>A</title>` + x.item + `</item></channel></rss>`))
		if err != nil {
			t.Fatal(err)
		}
		items, _ := NewFetcher(testConfig(), nil, nil).convert(&firehose.Feed{}, "https://x.example/", parsed, time.Now(), nil)
		if len(items) != 1 || items[0].URL != x.want {
			t.Errorf("%s: %+v, want link %q", x.item, items, x.want)
		}
	}
}

func TestPlainTitle(t *testing.T) {
	for in, want := range map[string]string{
		`Assent of the &lt;cite&gt;Defence Act&lt;/cite&gt;`: `Assent of the Defence Act`,
		`<em>One</em> and <EM class="x">two</EM>`:            `One and two`,
		`<b><i>Both</i></b>`:                                 `Both`,
		`CO<sub>2</sub> &amp; you`:                           `CO2 & you`,
		`10<sup>2</sup>`:                                     `10<sup>2</sup>`,
		`The <datasette-lite> Web Component`:                 `The <datasette-lite> Web Component`,
		`When to use <b> or <strong>`:                        `When to use <b> or <strong>`,
		`a < b and c </ d`:                                   `a < b and c </ d`,
		`<iframe>x</iframe> and <body>y</body>`:              `<iframe>x</iframe> and <body>y</body>`,
	} {
		if got := plainTitle(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}
