package feed

import (
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
)

// Date formats that gofeed doesn't read, found in real feeds. They carry no zone,
// so the feed's own applies, or UTC.
var looseDateLayouts = []string{
	"Mon, 2 January 2006 15:04:05", // Govstack
	"Mon, 2 Jan 2006 15:04:05",
	"2 January 2006 15:04:05",
	"2006-01-02 15:04:05", // SQL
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
	DateFromFeed = "feed"    // gofeed read it
	DateRescued  = "rescued" // one of the loose formats matched
	DateNone     = ""        // no usable date
)

// resolvePublished finds an entry's date, or returns a zero time and DateNone.
// Fetches and `firehose test` both use it.
func resolvePublished(entry *gofeed.Item, loc *time.Location) (time.Time, string) {
	// gofeed takes some of the loose formats to be in UTC, so try them first.
	if t, ok := parseLooseDate(entry.Published, loc); ok {
		return t, DateRescued
	}
	switch {
	case entry.PublishedParsed != nil:
		return *entry.PublishedParsed, DateFromFeed
	}
	if t, ok := parseLooseDate(entry.Updated, loc); ok {
		return t, DateRescued
	}
	if entry.UpdatedParsed != nil {
		return *entry.UpdatedParsed, DateFromFeed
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
