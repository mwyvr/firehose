package render

import (
	"strings"
	"testing"

	"github.com/mwyvr/firehose"
)

func TestExcerptTidy(t *testing.T) {
	const img = `<img src="https://x.example/a.png">`
	for in, want := range map[string]string{
		`<table><tr><td>` + img + `</td></tr></table>`:           "",
		`<table><tr><td>` + img + `</td><td>a</td></tr></table>`: "<table><tbody><tr><td></td><td>a</td></tr></tbody></table>",
		"<p><br></p><p></p><p>\u00a0</p><p>words</p>":            "<p>words</p>",
		`<p>one<b><br></b>two</p>`:                               "<p>one<b><br></b>two</p>",
		`<p>one</p><hr><p>two</p>`:                               "<p>one</p><hr><p>two</p>",
		`<p>see` + img + `now</p>`:                               "<p>see now</p>",
		`<p>see` + img + `.</p>`:                                 "<p>see.</p>",
		`<p>an<b></b>other</p>`:                                  "<p>another</p>",
		`<p>` + strings.Repeat("日", 20) + `</p>`:                 "<p>" + strings.Repeat("日", 6) + "\u2026</p>",
		`<p>日本、カナダ and more words</p>`:                           "<p>日本、カナダ and\u2026</p>",
	} {
		if got := excerpt(&firehose.Item{BodyHTML: in}, 6, firehose.ExcerptImageNone); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	it := &firehose.Item{SummaryHTML: `<table><tr><td>` + img + `</td></tr></table>`, BodyHTML: "<p>body</p>"}
	if got := excerpt(it, 6, firehose.ExcerptImageNone); got != "<p>body</p>" {
		t.Errorf("a summary without text hid the body: %q", got)
	}
}
