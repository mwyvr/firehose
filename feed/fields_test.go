package feed

import (
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

const roadsJSON = `{"meta":{}, "events":[
 {"id":"b/1","kind":"INCIDENT","created":"2026-12-30T14:16:43-07:00","text":"Slide. 3 < 4\n\nBridge closed.",
  "geo":{"type":"Point","at":[-120.56439361,55.95732665]},"roads":[{"name":"Old Rd","state":"CLOSED"}]},
 {"id":"b/2","kind":"WORK","created":1798600000000,"text":"<p>Work &amp; delays</p><script>x</script>",
  "geo":{"type":"Line","at":[[-122.7,58.02],[-122.8,58.1]]},"roads":[]},
 {"id":"b/3","kind":null,"created":"2026-12-31T06:59","text":null,"geo":{},"roads":[]}]}`

func roadFields() *firehose.Fields {
	return &firehose.Fields{
		Items: "events",
		ID:    firehose.FieldPattern{"id"},
		Title: firehose.FieldPattern{"{roads.0.name} ({roads.0.state})", "kind"},
		Link: firehose.FieldPattern{"https://map.example/?id={id}&lat={geo.at.1}&lon={geo.at.0}",
			"https://map.example/?lat={geo.at.0.1}&lon={geo.at.0.0}"},
		Date: firehose.FieldPattern{"created"},
		Text: firehose.FieldPattern{"text"},
	}
}

func TestFields(t *testing.T) {
	parsed, err := parseDocument(strings.NewReader(roadsJSON), roadFields())
	if err != nil {
		t.Fatal(err)
	}
	fd := &firehose.Feed{Timezone: "America/Dawson_Creek"}
	got, _ := NewFetcher(testConfig(), nil, nil).convert(fd, "https://x.example/", parsed, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	if len(got) != 3 {
		t.Fatalf("got %d items", len(got))
	}
	for i, want := range []firehose.Item{
		{GUID: "b/1", Title: "Old Rd (CLOSED)", URL: "https://map.example/?id=b%2F1&lat=55.95732665&lon=-120.56439361",
			BodyHTML: "<p>Slide. 3 &lt; 4</p><p>Bridge closed.</p>", Published: time.Date(2026, 12, 30, 21, 16, 43, 0, time.UTC)},
		{GUID: "b/2", Title: "WORK", URL: "https://map.example/?lat=58.02&lon=-122.7",
			BodyHTML: "<p>Work &amp; delays</p>", Published: time.UnixMilli(1798600000000).UTC()},
		{GUID: "b/3", Published: time.Date(2026, 12, 31, 13, 59, 0, 0, time.UTC)},
	} {
		if g := got[i]; g.GUID != want.GUID || g.Title != want.Title || g.URL != want.URL || g.BodyHTML != want.BodyHTML ||
			!g.Published.Equal(want.Published) || g.Undated || g.FullContent {
			t.Errorf("%d:\n got %+v\nwant %+v", i, *g, want)
		}
	}
}

func TestFieldsOfWholeDocument(t *testing.T) {
	fields := &firehose.Fields{Title: firehose.FieldPattern{"a.b"}}
	for doc, want := range map[string]int{`[{"a":{"b":"x"}},{"a":{"b":7}}]`: 2, `[]`: 0, `null`: 0} {
		if parsed, err := parseDocument(strings.NewReader(doc), fields); err != nil || len(parsed.Items) != want {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

func TestFieldsMistakes(t *testing.T) {
	for want, change := range map[string]func(*firehose.Fields){
		`no "event"`:                       func(f *firehose.Fields) { f.Items = "event" },
		"not a list":                       func(f *firehose.Fields) { f.Items = "meta" },
		`none of the 3 entries has "name"`: func(f *firehose.Fields) { f.Title = firehose.FieldPattern{"name"} },
		`fields.date: none`:                func(f *firehose.Fields) { f.Date = firehose.FieldPattern{"geo.at"} },
	} {
		fields := roadFields()
		change(fields)
		_, err := parseDocument(strings.NewReader(roadsJSON), fields)
		if err == nil || !strings.Contains(parseError(err, 1, "").Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if _, err := parseDocument(strings.NewReader("<html>"), roadFields()); err == nil {
		t.Error("a page that isn't JSON must fail")
	}
}
