package feed

import (
	stdjson "encoding/json"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/json"

	"github.com/mwyvr/firehose"
)

// parseDocument reads a feed, or the JSON that fields makes one.
func parseDocument(r io.Reader, fields *firehose.Fields) (*gofeed.Feed, error) {
	if fields == nil {
		return parseFeed(r)
	}
	return parseFields(r, fields)
}

// parseFields builds a JSON feed from the named fields and reads that.
func parseFields(r io.Reader, fields *firehose.Fields) (*gofeed.Feed, error) {
	var doc any
	dec := stdjson.NewDecoder(r)
	dec.UseNumber() // as written
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	found := doc
	if fields.Items != "" {
		var ok bool
		if found, ok = lookup(doc, fields.Items); !ok {
			return nil, firehose.Errorf(firehose.EINVALID, "fields.items: the document has no %q", fields.Items)
		}
	}
	entries, ok := found.([]any)
	if !ok && found != nil {
		return nil, firehose.Errorf(firehose.EINVALID, "fields.items: not a list")
	}

	src := &json.Feed{Version: "fields"}
	var texts []string
	titled, dated := false, false
	for _, entry := range entries {
		it := &json.Item{
			ID:            fill(entry, fields.ID, false),
			Title:         fill(entry, fields.Title, false),
			URL:           fill(entry, fields.Link, true),
			DatePublished: unixDate(fill(entry, fields.Date, false)),
		}
		titled, dated = titled || it.Title != "", dated || it.DatePublished != ""
		src.Items = append(src.Items, it)
		texts = append(texts, fill(entry, fields.Text, false))
	}
	// A misspelled path would otherwise only show as odd entries.
	for _, want := range []struct {
		name    string
		pattern firehose.FieldPattern
		found   bool
	}{{"title", fields.Title, titled}, {"date", fields.Date, dated}} {
		if len(entries) > 0 && len(want.pattern) > 0 && !want.found {
			return nil, firehose.Errorf(firehose.EINVALID, "fields.%s: none of the %d entries has %q",
				want.name, len(entries), strings.Join(want.pattern, `" or "`))
		}
	}

	out, err := new(jsonTranslator).Translate(src)
	if err != nil {
		return nil, err
	}
	for i, text := range texts {
		if !markup.MatchString(text) {
			text = textHTML(text)
		}
		out.Items[i].Description = text
	}
	return out, nil
}

// markup matches a tag that text is likely to have if it is HTML.
var markup = regexp.MustCompile(`(?i)</?(p|br|div|span|a|b|i|em|strong|ul|ol|li|table|h[1-6])\b[^<>]*>`)

// fill returns the first of the patterns that has all its fields. In a link, the
// fields after the start are escaped.
func fill(entry any, patterns firehose.FieldPattern, link bool) string {
	for _, p := range patterns {
		if !strings.Contains(p, "{") {
			p = "{" + p + "}"
		}
		whole := true
		at := 0
		var b strings.Builder
		for _, m := range firehose.FieldPlace.FindAllStringSubmatchIndex(p, -1) {
			b.WriteString(p[at:m[0]])
			at = m[1]
			value, ok := lookup(entry, p[m[2]:m[3]])
			s := scalar(value)
			if !ok || s == "" {
				whole = false
				break
			}
			if link && m[0] > 0 {
				s = url.QueryEscape(s)
			}
			b.WriteString(s)
		}
		if whole {
			b.WriteString(p[at:])
			return strings.TrimSpace(b.String())
		}
	}
	return ""
}

// lookup follows a path of names and list positions: "roads.0.name".
func lookup(v any, path string) (any, bool) {
	for _, step := range strings.Split(path, ".") {
		switch at := v.(type) {
		case map[string]any:
			next, ok := at[step]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(at) {
				return nil, false
			}
			v = at[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// scalar is a value as text, or "" for null, a list, or an object.
func scalar(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case stdjson.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// unixDate rewrites a date given as seconds or milliseconds since 1970.
func unixDate(s string) string {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1e8 { // a year, or 20270102
		return s
	}
	t := time.Unix(n, 0)
	if n >= 1e11 {
		t = time.UnixMilli(n)
	}
	return t.UTC().Format(time.RFC3339)
}
