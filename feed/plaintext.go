package feed

import (
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/atom"
	"github.com/mmcdole/gofeed/json"
)

// gofeed puts plain text and HTML in the same fields. These translators turn the
// plain text into HTML, so that what looks like a tag in it survives.

type jsonTranslator struct{ gofeed.DefaultJSONTranslator }

func (t *jsonTranslator) Translate(feed any) (*gofeed.Feed, error) {
	src, ok := feed.(*json.Feed)
	if ok { // gofeed trips over a null
		src.Items = slices.DeleteFunc(src.Items, func(it *json.Item) bool { return it == nil })
	}
	out, err := t.DefaultJSONTranslator.Translate(feed)
	if err != nil || !ok || len(src.Items) != len(out.Items) {
		return out, err
	}
	for i, item := range src.Items {
		if item.ContentHTML == "" {
			out.Items[i].Content = textHTML(item.ContentText)
		}
		out.Items[i].Description = textHTML(item.Summary)
	}
	return out, nil
}

// atomTranslator goes only by a type of text. Without a type the content should be
// text too, but many feeds send HTML there. The summary's type isn't kept.
type atomTranslator struct{ gofeed.DefaultAtomTranslator }

func (t *atomTranslator) Translate(feed any) (*gofeed.Feed, error) {
	out, err := t.DefaultAtomTranslator.Translate(feed)
	src, ok := feed.(*atom.Feed)
	if err != nil || !ok || len(src.Entries) != len(out.Items) {
		return out, err
	}
	for i, entry := range src.Entries {
		if c := entry.Content; c != nil && isPlainText(c.Type) {
			out.Items[i].Content = textHTML(c.Value)
		}
	}
	return out, nil
}

func isPlainText(typ string) bool {
	typ, _, _ = strings.Cut(strings.ToLower(typ), ";")
	typ = strings.TrimSpace(typ)
	return typ == "text" || typ == "text/plain"
}

var blankLines = regexp.MustCompile(`\n[ \t]*(\n[ \t]*)+`)

// textHTML returns plain text as HTML: a paragraph for each block of lines.
func textHTML(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	s = blankLines.ReplaceAllString(html.EscapeString(s), "</p><p>")
	return "<p>" + strings.ReplaceAll(s, "\n", "<br>") + "</p>"
}
