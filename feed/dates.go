package feed

import (
	"regexp"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
)

// Date formats that gofeed doesn't read, found in real feeds. They carry no zone,
// so the feed's own applies, or UTC.
var looseDateLayouts = []string{
	"Mon, 2 January 2006 15:04:05", // Govstack
	"2 January 2006 15:04:05",
	"2006-01-02T15:04",
}

// zoned matches a date without a time that still names an offset.
// zoneless matches one that ends with its time, or its time and year, or has no time.
var (
	zoned    = regexp.MustCompile(`^[^:]*\s[+-]\d{4}$`)
	zoneless = regexp.MustCompile(`(?i)^[^:]+(:\d{1,2}(:\d{1,2}(\.\d+)?)?\s*([ap]\.?m\.?)?(\s\d{4})?)?$`)
)

// inZone moves a date that gofeed took to be in UTC, because raw names no zone,
// to loc.
func inZone(t time.Time, raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if zoned.MatchString(raw) || !zoneless.MatchString(raw) {
		return t, false
	}
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc), true
}

// parseLooseDate tries the formats above, in loc.
func parseLooseDate(raw string, loc *time.Location) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range looseDateLayouts {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// feedLocation is a feed's timezone, or UTC.
func feedLocation(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// How an entry's date was found. `firehose test` reports it, so a feed without
// usable dates shows up before it is added.
const (
	DateFromFeed = "feed"    // it names its zone
	DateRescued  = "rescued" // the feed's zone was assumed
	DateNone     = ""        // no usable date
)

// resolvePublished finds an entry's date, or returns a zero time and DateNone.
// Fetches and `firehose test` both use it.
func resolvePublished(entry *gofeed.Item, loc *time.Location) (time.Time, string) {
	for _, date := range []struct {
		raw    string
		parsed *time.Time
	}{{entry.Published, entry.PublishedParsed}, {entry.Updated, entry.UpdatedParsed}} {
		if date.parsed != nil {
			if t, assumed := inZone(*date.parsed, date.raw, loc); assumed {
				return t, DateRescued
			}
			return *date.parsed, DateFromFeed
		}
		if t, ok := parseLooseDate(date.raw, loc); ok {
			return t, DateRescued
		}
	}
	return time.Time{}, DateNone
}

// rawDate is the entry's date as the feed wrote it.
func rawDate(entry *gofeed.Item) string {
	if entry.Published != "" {
		return entry.Published
	}
	return entry.Updated
}
