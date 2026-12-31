package feed

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

func bodyOf(t *testing.T, doc string) *firehose.Item {
	t.Helper()
	parsed, err := parseFeed(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := NewFetcher(testConfig(), nil, nil).convert(&firehose.Feed{}, "https://x.example/", parsed, time.Now(), nil)
	if len(got) != 1 {
		t.Fatalf("%d items", len(got))
	}
	return got[0]
}

func TestJSONFeedPlainText(t *testing.T) {
	for _, tt := range []struct{ html, text, summary, body, short string }{
		{"", "Use <vector> &amp; <b>x</b>", "", "<p>Use &lt;vector&gt; &amp;amp; &lt;b&gt;x&lt;/b&gt;</p>", ""},
		{"", "one\r\ntwo\n \n\nthree\n", "a < b", "<p>one<br>two</p><p>three</p>", "<p>a &lt; b</p>"},
		{"<p><b>x</b></p>", "x", "<i>", "<p><b>x</b></p>", "<p>&lt;i&gt;</p>"},
		{"", "", "only <this>", "<p>only &lt;this&gt;</p>", ""},
	} {
		doc, _ := json.Marshal(map[string]any{"version": "https://jsonfeed.org/version/1.1", "title": "T",
			"items": []any{map[string]string{"id": "1", "content_html": tt.html, "content_text": tt.text, "summary": tt.summary}}})
		it := bodyOf(t, string(doc))
		if it.BodyHTML != tt.body || it.SummaryHTML != tt.short {
			t.Errorf("%+v\n got %q, summary %q", tt, it.BodyHTML, it.SummaryHTML)
		}
	}
}

func TestAtomPlainText(t *testing.T) {
	for typ, want := range map[string]string{
		`type="text"`:                      "<p>a &lt;b&gt;c&lt;/b&gt;</p>",
		`type="text/plain; charset=utf-8"`: "<p>a &lt;b&gt;c&lt;/b&gt;</p>",
		`type="html"`:                      "a <b>c</b>",
		``:                                 "a <b>c</b>", // many feeds mean HTML
	} {
		it := bodyOf(t, `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>1</id><title>T</title><content `+typ+`>a &lt;b&gt;c&lt;/b&gt;</content></entry></feed>`)
		if it.BodyHTML != want {
			t.Errorf("%s: got %q, want %q", typ, it.BodyHTML, want)
		}
	}
}
