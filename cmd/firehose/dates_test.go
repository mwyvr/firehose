package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mwyvr/firehose/sqlite"
)

func writeLocalConfig(t *testing.T, dir, extra string) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	body := fmt.Sprintf("[settings]\noutput_dir = %q\ncache_db = %q\n[[output]]\nname=\"all\"\nfile=\"index.html\"\n[[feed]]\nurl = %q\n%s\n",
		dir, filepath.Join(dir, "cache.db"), filepath.Join(dir, "f.xml"), extra)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// feedTick moves each written feed's mtime on, so a run sees it as changed.
var feedTick int

func writeLocalFeed(t *testing.T, dir, items string) {
	t.Helper()
	path := filepath.Join(dir, "f.xml")
	if err := os.WriteFile(path, []byte(`<rss version="2.0"><channel><title>T</title>`+items+`</channel></rss>`), 0o600); err != nil {
		t.Fatal(err)
	}
	feedTick++
	when := time.Now().Add(time.Duration(feedTick) * time.Second)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func withCache(t *testing.T, dir string, f func(*sqlite.DB)) {
	t.Helper()
	db := sqlite.NewDB(filepath.Join(dir, "cache.db"), time.UTC)
	if err := db.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	f(db)
}

func runLocal(t *testing.T, path string) {
	t.Helper()
	if err := runGenerate(context.Background(), path, true, ""); err != nil {
		t.Fatalf("generate: %v", err)
	}
}

func TestFarFutureDateDoesNotFailRuns(t *testing.T) {
	dir := t.TempDir()
	writeLocalFeed(t, dir, `<item><title>far</title><guid>b</guid><pubDate>Fri, 31 Dec 9999 23:00:00 -0500</pubDate></item>`)
	cfg := writeLocalConfig(t, dir, "")
	runLocal(t, cfg)

	// A cache from before the fix heals itself.
	withCache(t, dir, func(db *sqlite.DB) {
		if _, err := db.Exec(`UPDATE item SET published = '10000-01-01 04:00:00 +0000 UTC'`); err != nil {
			t.Fatal(err)
		}
	})
	runLocal(t, cfg)
	runLocal(t, cfg)
}

func storedDate(t *testing.T, dir, guid string) (at time.Time, ok bool) {
	t.Helper()
	withCache(t, dir, func(db *sqlite.DB) {
		ok = db.QueryRow(`SELECT published FROM item WHERE guid = ?`, guid).Scan(&at) == nil
	})
	return at, ok
}

func ageCache(t *testing.T, dir string, days int) time.Time {
	t.Helper()
	old := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour).Truncate(time.Second)
	withCache(t, dir, func(db *sqlite.DB) {
		if _, err := db.Exec(`UPDATE item SET published = ?, fetched_at = ?`, old, old); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE feed SET last_success = ?`, old); err != nil {
			t.Fatal(err)
		}
	})
	return old
}

func TestUndatedKeepsFirstSeen(t *testing.T) {
	const e = `<item><title>evergreen</title><guid>e</guid></item>`
	dir := t.TempDir()
	writeLocalFeed(t, dir, e)
	runLocal(t, writeLocalConfig(t, dir, ""))

	old := ageCache(t, dir, 13)
	runLocal(t, writeLocalConfig(t, dir, `exclude = ["zzz"]`))
	if at, _ := storedDate(t, dir, "e"); !at.Equal(old) {
		t.Errorf("settings change re-dated it: %v, want %v", at, old)
	}

	old = ageCache(t, dir, 31)
	cfg := writeLocalConfig(t, dir, `exclude = ["zzz"]`)
	runLocal(t, cfg) // unchanged file, then purge
	writeLocalFeed(t, dir, e)
	runLocal(t, cfg)
	if at, ok := storedDate(t, dir, "e"); !ok || !at.Equal(old) {
		t.Errorf("retention brought it back as new: %v %v, want %v", at, ok, old)
	}

	writeLocalFeed(t, dir, `<item><title>next</title><guid>n</guid></item>`)
	runLocal(t, cfg)
	if _, ok := storedDate(t, dir, "e"); ok {
		t.Error("an entry the feed dropped must still be purged")
	}
}

func TestFutureDatesCountAsNone(t *testing.T) {
	dir := t.TempDir()
	entry := func(guid string, ahead time.Duration) string {
		return fmt.Sprintf(`<item><title>%[1]s</title><guid>%[1]s</guid><pubDate>%[2]s</pubDate></item>`,
			guid, time.Now().UTC().Add(ahead).Format(time.RFC1123Z))
	}
	feed := entry("far", 5*365*24*time.Hour) + entry("near", 5*time.Minute)
	writeLocalFeed(t, dir, feed)
	cfg := writeLocalConfig(t, dir, "")
	runLocal(t, cfg)

	first, _ := storedDate(t, dir, "far")
	if d := time.Since(first); d < 0 || d > time.Minute {
		t.Errorf("far: stored as %v, want the fetch time", first)
	}
	if at, _ := storedDate(t, dir, "near"); time.Until(at) < 3*time.Minute {
		t.Errorf("near: stored as %v, want the feed's date", at)
	}

	writeLocalFeed(t, dir, feed)
	runLocal(t, cfg)
	if at, _ := storedDate(t, dir, "far"); !at.Equal(first) {
		t.Errorf("far: re-dated to %v, want %v", at, first)
	}
}

func TestStoredFutureDatesHeal(t *testing.T) {
	dir := t.TempDir()
	writeLocalFeed(t, dir, `<item><title>a</title><guid>a</guid></item><item><title>b</title><guid>b</guid></item>`)
	cfg := writeLocalConfig(t, dir, "")
	runLocal(t, cfg)
	fetched := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	near := fetched.Add(20 * time.Hour)
	withCache(t, dir, func(db *sqlite.DB) {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE item SET published = ?, fetched_at = ?, undated = 0`, []any{near, fetched}},
			{`UPDATE item SET published = ? WHERE guid = 'a'`, []any{fetched.AddDate(5, 0, 0)}},
			{`DELETE FROM schema_migrations WHERE name = '0005_future_dates.sql'`, nil},
		} {
			if _, err := db.Exec(q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
	})
	runLocal(t, cfg)
	if at, _ := storedDate(t, dir, "a"); !at.Equal(fetched) {
		t.Errorf("a: %v, want %v", at, fetched)
	}
	if at, _ := storedDate(t, dir, "b"); !at.Equal(near) {
		t.Errorf("b: %v, want %v", at, near)
	}
}
