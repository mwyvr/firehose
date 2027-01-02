package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// An outage feed like BC Hydro's: new GUIDs and dates each time, one GUID for all
// that is restored, and one link for it too.
func outage(name, link string, at time.Time) string {
	return fmt.Sprintf(`<item><title>%s</title><link>https://x.example/%s</link><guid>%s%d</guid><pubDate>%s</pubDate></item>`,
		name, link, link, at.Unix(), at.UTC().Format(time.RFC1123Z))
}

func TestCurrentOnly(t *testing.T) {
	s, dir := newSite(t), t.TempDir()
	feed := fmt.Sprintf("url = %q\ncurrent_only = true", s.URL+"/feed")
	now := time.Now().Truncate(time.Second)
	old := now.Add(-90 * 24 * time.Hour)
	next := func(items string) string {
		s.items, s.etag = items, fmt.Sprintf(`"%d"`, s.full)
		return pass(t, dir, feed)
	}

	first := next(outage("Out at 8 St", "map#1", now.Add(-2*time.Hour)) + outage("Out at Hwy 97", "map#2", now.Add(-2*time.Hour)) +
		outage("Old bridge closed", "map#3", old))
	wantShown(t, "first", first, []string{"Out at 8 St", "Out at Hwy 97", "Old bridge closed"}, nil)

	later := next(outage("Out at 8 St", "map#1", now) + outage("Old bridge closed", "map#3", old) +
		outage("Back at Hwy 97", "list#back", now) + outage("Back at Rolla Rd", "list#back", now))
	wantShown(t, "later", later, []string{"Out at 8 St", "Old bridge closed", "Back at Hwy 97", "Back at Rolla Rd"}, []string{"Out at Hwy 97"})
	if n := strings.Count(later, ">Out at 8 St<"); n != 1 {
		t.Errorf("an outage that goes on shows %d times", n)
	}
	seen := regexp.MustCompile(`Out at 8 St<(?s:.*?)datetime="([^"]+)"`)
	if m := seen.FindStringSubmatch(later); m == nil {
		t.Error("no time shown")
	} else if at, err := time.Parse(time.RFC3339, m[1]); err != nil || !at.Equal(now.Add(-2*time.Hour)) {
		t.Errorf("first seen at %s, shown as %s", now.Add(-2*time.Hour), m[1])
	}

	s.status = http.StatusBadGateway
	wantShown(t, "site down", pass(t, dir, feed), []string{"Out at 8 St"}, nil)
	s.status = 0

	wantShown(t, "all over", next(""), nil, []string{"Out at 8 St", "Old bridge closed", "Back at"})
	health, err := os.ReadFile(filepath.Join(dir, "firehose.html"))
	if err != nil {
		t.Fatal(err)
	}
	wantShown(t, "health", string(health), []string{"nothing listed now"}, []string{"no entries"})

	// Turned off, it is an ordinary feed again, without copies of its entries.
	next(outage("Out at 8 St", "map#1", now))
	feed = fmt.Sprintf("url = %q", s.URL+"/feed")
	if n := strings.Count(next(outage("Out at 8 St", "map#1", now)), ">Out at 8 St<"); n != 1 {
		t.Errorf("turned off: shown %d times", n)
	}
}
