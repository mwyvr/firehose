package sqlite_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/sqlite"
)

// newTestDB opens a database in memory.
func newTestDB(t *testing.T) *sqlite.DB {
	t.Helper()
	db := sqlite.NewDB(":memory:", time.UTC)
	if err := db.Open(context.Background()); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestMigrateIdempotent(t *testing.T) {
	// In a file, since a database in memory would be a new one the second time.
	path := filepath.Join(t.TempDir(), "cache.db")

	db1 := sqlite.NewDB(path, time.UTC)
	if err := db1.Open(context.Background()); err != nil {
		t.Fatalf("first open: %v", err)
	}
	if err := db1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	db2 := sqlite.NewDB(path, time.UTC)
	if err := db2.Open(context.Background()); err != nil {
		t.Fatalf("second open (re-migrate) failed: %v", err)
	}
	_ = db2.Close()
}

func TestFeedSyncInsertUpdateDelete(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs := sqlite.NewFeedService(db)

	// Insert two feeds.
	err := fs.SyncFeeds(ctx, []*firehose.Feed{
		{URL: "https://a.example/feed", Title: "A", Categories: []string{"gov"}},
		{URL: "https://b.example/feed", Title: "B", Categories: []string{"tech", "ai"}},
	})
	if err != nil {
		t.Fatalf("sync insert: %v", err)
	}

	feeds, err := fs.FindFeeds(ctx, firehose.FeedFilter{})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(feeds) != 2 {
		t.Fatalf("want 2 feeds, got %d", len(feeds))
	}

	// Fetch A, then drop B, add C, and rename A.
	if err := fs.UpdateFeed(ctx, feeds[0].ID, firehose.FeedUpdate{
		ETag: strptr(`"abc"`), FailCount: intptr(3),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}

	err = fs.SyncFeeds(ctx, []*firehose.Feed{
		{URL: "https://a.example/feed", Title: "A2", Categories: []string{"gov", "em"}},
		{URL: "https://c.example/feed", Title: "C", Categories: []string{"food"}},
	})
	if err != nil {
		t.Fatalf("sync reconcile: %v", err)
	}

	a := feedAt(t, fs, "https://a.example/feed")
	if a.Title != "A2" {
		t.Errorf("title not updated: %q", a.Title)
	}
	if a.ETag != `"abc"` || a.FailCount != 3 {
		t.Errorf("fetch state not preserved across sync: etag=%q fail=%d", a.ETag, a.FailCount)
	}
	if len(a.Categories) != 2 {
		t.Errorf("categories not updated: %v", a.Categories)
	}

	if left, err := fs.FindFeeds(ctx, firehose.FeedFilter{URL: "https://b.example/feed"}); err != nil || len(left) != 0 {
		t.Errorf("feed B should be deleted, got %v, err=%v", left, err)
	}
}

func TestItemUpsertPreservesID(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs := sqlite.NewFeedService(db)
	is := sqlite.NewItemService(db)

	if err := fs.SyncFeeds(ctx, []*firehose.Feed{
		{URL: "https://a.example/feed", Categories: []string{"gov"}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	feed := feedAt(t, fs, "https://a.example/feed")

	now := time.Now().UTC().Truncate(time.Second)
	item := &firehose.Item{
		FeedID: feed.ID, GUID: "guid-1", Title: "First",
		Published: now, FetchedAt: now, FullContent: true, WordCount: 100,
	}
	if err := is.UpsertItems(ctx, []*firehose.Item{item}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	firstID := item.ID
	if firstID.IsNil() {
		t.Fatal("id not assigned on insert")
	}

	// The entry again, with a new title.
	update := &firehose.Item{
		FeedID: feed.ID, GUID: "guid-1", Title: "First (edited)",
		Published: now, FetchedAt: now.Add(time.Hour), WordCount: 120,
	}
	if err := is.UpsertItems(ctx, []*firehose.Item{update}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if update.ID != firstID {
		t.Errorf("id not preserved on re-publish: was %s now %s", firstID, update.ID)
	}

	items, err := is.FindItems(ctx, firehose.ItemFilter{})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("re-publish created a duplicate: %d items", len(items))
	}
	if items[0].Title != "First (edited)" {
		t.Errorf("content not updated: %q", items[0].Title)
	}
}

func TestItemCategoryFilterAndAllRiver(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs := sqlite.NewFeedService(db)
	is := sqlite.NewItemService(db)

	_ = fs.SyncFeeds(ctx, []*firehose.Feed{
		{URL: "https://gov.example/f", Categories: []string{"gov", "em"}},
		{URL: "https://tech.example/f", Categories: []string{"tech"}},
	})
	gov := feedAt(t, fs, "https://gov.example/f")
	tech := feedAt(t, fs, "https://tech.example/f")

	now := time.Now().UTC()
	_ = is.UpsertItems(ctx, []*firehose.Item{
		{FeedID: gov.ID, GUID: "g1", Title: "gov item", Published: now, FetchedAt: now},
		{FeedID: tech.ID, GUID: "t1", Title: "tech item", Published: now.Add(-time.Minute), FetchedAt: now},
	})

	// No categories: both.
	all, _ := is.FindItems(ctx, firehose.ItemFilter{})
	if len(all) != 2 {
		t.Fatalf("ALL river: want 2, got %d", len(all))
	}
	// Newest first.
	if all[0].Title != "gov item" {
		t.Errorf("river not newest-first: %q first", all[0].Title)
	}

	// gov or em: only the gov item.
	govItems, _ := is.FindItems(ctx, firehose.ItemFilter{Categories: []string{"gov", "em"}})
	if len(govItems) != 1 || govItems[0].Title != "gov item" {
		t.Errorf("gov section wrong: %v", govItems)
	}
}

func TestPurgeExpired(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs := sqlite.NewFeedService(db)
	is := sqlite.NewItemService(db)

	_ = fs.SyncFeeds(ctx, []*firehose.Feed{{URL: "https://a.example/f", Categories: []string{"x"}}})
	feed := feedAt(t, fs, "https://a.example/f")

	now := time.Now().UTC()
	old := now.Add(-40 * 24 * time.Hour)
	_ = is.UpsertItems(ctx, []*firehose.Item{
		{FeedID: feed.ID, GUID: "fresh", Published: now, FetchedAt: now},
		{FeedID: feed.ID, GUID: "stale", Published: old, FetchedAt: old},
	})

	cutoff := now.Add(-30 * 24 * time.Hour)
	n, err := is.PurgeExpired(ctx, cutoff)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if n != 1 {
		t.Errorf("want 1 purged, got %d", n)
	}
	left, _ := is.FindItems(ctx, firehose.ItemFilter{})
	if len(left) != 1 {
		t.Errorf("want 1 remaining, got %d", len(left))
	}
}

// feedAt returns the one feed stored for url.
func feedAt(t *testing.T, fs *sqlite.FeedService, url string) *firehose.Feed {
	t.Helper()
	feeds, err := fs.FindFeeds(context.Background(), firehose.FeedFilter{URL: url})
	if err != nil || len(feeds) != 1 {
		t.Fatalf("feeds at %s: %v, err=%v", url, feeds, err)
	}
	return feeds[0]
}

func strptr(s string) *string { return &s }
func intptr(i int) *int       { return &i }

// Changing a feed's URL and changing it back leaves one feed.
func TestSyncFeedsFlipFlop(t *testing.T) {
	db := newTestDB(t)
	fs := sqlite.NewFeedService(db)
	ctx := context.Background()

	sync := func(url string) {
		t.Helper()
		if err := fs.SyncFeeds(ctx, []*firehose.Feed{{URL: url, Title: "HN", Categories: []string{"tech"}}}); err != nil {
			t.Fatalf("sync %s: %v", url, err)
		}
	}
	urls := func() []string {
		t.Helper()
		got, err := fs.FindFeeds(ctx, firehose.FeedFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range got {
			out = append(out, f.URL)
		}
		return out
	}

	orig := "https://news.ycombinator.com/rss"
	alt := "https://hnrss.org/frontpage"

	sync(orig)
	sync(alt)  // user swaps
	sync(orig) // user swaps back

	got := urls()
	if len(got) != 1 || got[0] != orig {
		t.Fatalf("after flip-flop want exactly [%s], got %v", orig, got)
	}
}

// TestMigrateAddsCanonicalURL opens a database that predates migration 0002.
func TestMigrateAddsCanonicalURL(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cache.db")
	feeds := []*firehose.Feed{{URL: "https://a.example/feed", Title: "A"}}

	db := sqlite.NewDB(path, time.UTC)
	if err := db.Open(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewFeedService(db).SyncFeeds(ctx, feeds); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE feed DROP COLUMN canonical_url`,
		`DELETE FROM schema_migrations WHERE name = '0002_canonical_url.sql'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	db = sqlite.NewDB(path, time.UTC)
	if err := db.Open(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	defer func() { _ = db.Close() }()
	f := feedAt(t, sqlite.NewFeedService(db), feeds[0].URL)
	if f.Title != "A" || f.CanonicalURL != "" {
		t.Errorf("after migration: %+v", f)
	}
}

// Two feeds that moved to one address, replaced in the config by that address:
// the oldest row takes it, every time.
func TestSyncFeedsSharedRedirectTarget(t *testing.T) {
	ctx := context.Background()
	const target = "https://new.example/feed"
	for range 50 {
		fs := sqlite.NewFeedService(newTestDB(t))
		if err := fs.SyncFeeds(ctx, []*firehose.Feed{{URL: "https://b.example/feed"}, {URL: "https://a.example/feed"}}); err != nil {
			t.Fatal(err)
		}
		oldest := feedAt(t, fs, "https://b.example/feed")
		both, _ := fs.FindFeeds(ctx, firehose.FeedFilter{})
		for _, f := range both {
			if err := fs.UpdateFeed(ctx, f.ID, firehose.FeedUpdate{CanonicalURL: strptr(target)}); err != nil {
				t.Fatal(err)
			}
		}
		if err := fs.SyncFeeds(ctx, []*firehose.Feed{{URL: target}}); err != nil {
			t.Fatal(err)
		}
		left, _ := fs.FindFeeds(ctx, firehose.FeedFilter{})
		if len(left) != 1 || left[0].ID != oldest.ID || left[0].URL != target {
			t.Fatalf("want only feed %d at the target, got %+v", oldest.ID, left)
		}
	}
}

func TestReplaceItemsIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	if err := sqlite.NewFeedService(db).SyncFeeds(ctx, []*firehose.Feed{{URL: "https://a.example/f"}, {URL: "https://b.example/f"}}); err != nil {
		t.Fatal(err)
	}
	items := sqlite.NewItemService(db)
	item := func(feed int64, guid string) *firehose.Item {
		return &firehose.Item{FeedID: feed, GUID: guid, Published: time.Now(), FetchedAt: time.Now()}
	}
	guids := func() string {
		got, err := items.FindItems(ctx, firehose.ItemFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range got {
			out = append(out, it.GUID)
		}
		return strings.Join(out, " ")
	}
	if err := items.UpsertItems(ctx, []*firehose.Item{item(2, "other"), item(1, "old")}); err != nil {
		t.Fatal(err)
	}

	// Feed 99 does not exist, so the insert fails after the delete.
	if err := items.ReplaceItems(ctx, 1, []*firehose.Item{item(99, "new")}); err == nil {
		t.Fatal("want an error")
	}
	if got := guids(); got != "old other" && got != "other old" {
		t.Errorf("after a failed replace: %q", got)
	}
	if err := items.ReplaceItems(ctx, 1, []*firehose.Item{item(1, "new")}); err != nil {
		t.Fatal(err)
	}
	if got := guids(); got != "new other" && got != "other new" {
		t.Errorf("after replace: %q", got)
	}
}

func TestCachePathIsLiteral(t *testing.T) {
	for _, name := range []string{"a#1.db", "a?1.db", "a%41.db", "a b.db"} {
		path := filepath.Join(t.TempDir(), name)
		db := sqlite.NewDB(path, time.UTC)
		if err := db.Open(context.Background()); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%q: not the file that was written", name)
		}
	}
}

func TestFeedErrorsHideCredentials(t *testing.T) {
	ctx := context.Background()
	const secret = "https://user:s3cret@a.example/"
	const old, moved = secret + "old", secret + "new"
	stored := []*firehose.Feed{{URL: old}}

	for _, tt := range []struct {
		name, trigger string
		feeds         []*firehose.Feed
	}{
		{"insert", "INSERT", []*firehose.Feed{{URL: old}, {URL: secret + "other"}}},
		{"update", "UPDATE", stored},
		{"update title", "UPDATE", []*firehose.Feed{{URL: old, Title: "A"}}},
		{"rename", "UPDATE", []*firehose.Feed{{URL: moved}}},
		{"delete", "DELETE", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cache.db")
			db := sqlite.NewDB(path, time.UTC)
			if err := db.Open(ctx); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			fs := sqlite.NewFeedService(db)
			if err := fs.SyncFeeds(ctx, stored); err != nil {
				t.Fatal(err)
			}
			if tt.name == "rename" {
				if err := fs.UpdateFeed(ctx, 1, firehose.FeedUpdate{CanonicalURL: strptr(moved)}); err != nil {
					t.Fatal(err)
				}
			}
			raw, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = raw.ExecContext(ctx, "CREATE TRIGGER fail BEFORE "+tt.trigger+" ON feed BEGIN SELECT RAISE(ABORT, 'no'); END")
			_ = raw.Close()
			if err != nil {
				t.Fatal(err)
			}

			err = fs.SyncFeeds(ctx, tt.feeds)
			if err == nil {
				t.Fatal("want an error")
			}
			verb, _, _ := strings.Cut(tt.name, " ")
			if msg := err.Error(); !strings.Contains(msg, verb+" feed https://a.example/") {
				t.Errorf("got %s", msg)
			}
		})
	}
}

// A run started by hand can overlap the timer's.
func TestOverlappingRunsWait(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "cache.db")
	errs := make(chan error)
	for range 2 {
		db := sqlite.NewDB(path, time.UTC)
		if err := db.Open(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		go func() {
			var err error
			for i := 0; i < 200 && err == nil; i++ {
				err = sqlite.NewFeedService(db).SyncFeeds(ctx, []*firehose.Feed{{URL: "https://x.example/feed", Title: string(rune('a' + i%26))}})
			}
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestOverlappingRunsMigrateOnce(t *testing.T) {
	ctx := context.Background()
	for range 10 {
		path := filepath.Join(t.TempDir(), "cache.db")
		// The file exists and is in WAL mode, as before an upgrade.
		old, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(`CREATE TABLE x (y)`); err != nil {
			t.Fatal(err)
		}
		_ = old.Close()
		errs := make(chan error)
		for range 2 {
			go func() {
				db := sqlite.NewDB(path, time.UTC)
				err := db.Open(ctx)
				_ = db.Close()
				errs <- err
			}()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
	}
}

// Stories with the same time keep the feed's order, and one added later goes first.
func TestSameTimeKeepsFeedOrder(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs, is := sqlite.NewFeedService(db), sqlite.NewItemService(db)
	if err := fs.SyncFeeds(ctx, []*firehose.Feed{{URL: "https://x.example/feed"}}); err != nil {
		t.Fatal(err)
	}
	feeds, err := fs.FindFeeds(ctx, firehose.FeedFilter{})
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		listed []string
		store  func(context.Context, []*firehose.Item) error
	}{
		{[]string{"c", "b", "a"}, is.UpsertItems},
		{[]string{"d", "c", "b", "a"}, is.UpsertItems},
		{[]string{"d", "c", "b", "a"}, func(ctx context.Context, items []*firehose.Item) error {
			return is.ReplaceItems(ctx, feeds[0].ID, items)
		}},
	} {
		var items []*firehose.Item
		for _, guid := range c.listed {
			items = append(items, &firehose.Item{FeedID: feeds[0].ID, GUID: guid, Published: day, FetchedAt: day})
		}
		if err := c.store(ctx, items); err != nil {
			t.Fatal(err)
		}
		stored, err := is.FindItems(ctx, firehose.ItemFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range stored {
			got = append(got, it.GUID)
		}
		if !slices.Equal(got, c.listed) {
			t.Errorf("listed %v, got %v", c.listed, got)
		}
	}
}

// A story dated hours ahead keeps its first-seen time, even once that date has come.
func TestFutureDateThatHasCome(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	fs, is := sqlite.NewFeedService(db), sqlite.NewItemService(db)
	if err := fs.SyncFeeds(ctx, []*firehose.Feed{{URL: "https://a.example/feed"}}); err != nil {
		t.Fatal(err)
	}
	feed := feedAt(t, fs, "https://a.example/feed")
	seen := time.Now().UTC().Truncate(time.Second).Add(-5 * time.Hour)
	claimed := seen.Add(4 * time.Hour)
	for i, step := range []struct {
		published time.Time
		undated   bool
	}{
		{seen, true}, {seen.Add(time.Hour), true}, // not come yet
		{claimed, false}, {claimed, false}, // come
	} {
		story := func() []*firehose.Item {
			return []*firehose.Item{{FeedID: feed.ID, GUID: "g", Title: "g", Published: step.published, Undated: step.undated, FetchedAt: step.published}}
		}
		if err := is.UpsertItems(ctx, story()); err != nil {
			t.Fatal(err)
		}
		if err := is.ReplaceItems(ctx, feed.ID, story()); err != nil { // as after an upgrade
			t.Fatal(err)
		}
		items, err := is.FindItems(ctx, firehose.ItemFilter{FeedID: feed.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || !items[0].Published.Equal(seen) || !items[0].Undated {
			t.Errorf("fetch %d: %+v, want %v", i+1, items[0], seen)
		}
	}
}

func TestCurrentOnlyKeepsFirstTimeAndAge(t *testing.T) {
	ctx, db := context.Background(), newTestDB(t)
	feeds, items := sqlite.NewFeedService(db), sqlite.NewItemService(db)
	conf := &firehose.Feed{URL: "https://x.example/feed", CurrentOnly: true}
	if err := feeds.SyncFeeds(ctx, []*firehose.Feed{conf}); err != nil {
		t.Fatal(err)
	}
	stored, err := feeds.FindFeeds(ctx, firehose.FeedFilter{})
	if err != nil {
		t.Fatal(err)
	}
	id, now := stored[0].ID, time.Now().UTC().Truncate(time.Second)
	first := now.Add(-90 * 24 * time.Hour)
	for _, at := range []time.Time{first, now} {
		if err := items.ReplaceItems(ctx, id, []*firehose.Item{{FeedID: id, GUID: "a", Title: "a", Published: at, FetchedAt: now}}); err != nil {
			t.Fatal(err)
		}
		if _, err := items.PurgeExpired(ctx, now.Add(-30*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	recent := firehose.ItemFilter{Since: now.Add(-24 * time.Hour)}
	got, err := items.FindItems(ctx, recent)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Published.Equal(first) || got[0].Undated {
		t.Fatalf("got %+v", got)
	}

	conf.CurrentOnly = false
	if err := feeds.SyncFeeds(ctx, []*firehose.Feed{conf}); err != nil {
		t.Fatal(err)
	}
	if got, _ = items.FindItems(ctx, recent); len(got) != 0 {
		t.Error("turned off: still shown whatever its age")
	}
}
