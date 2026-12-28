package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/mwyvr/firehose"
)

// categorySep joins a feed's categories in one column. Config validation keeps line
// breaks out of them.
const categorySep = "\n"

// decodeCategories splits a stored list.
func decodeCategories(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, categorySep)
}

// FeedService implements firehose.FeedService.
type FeedService struct {
	db *DB
}

// NewFeedService returns a FeedService using db.
func NewFeedService(db *DB) *FeedService { return &FeedService{db: db} }

var _ firehose.FeedService = (*FeedService)(nil)

// FindFeeds implements firehose.FeedService.
func (s *FeedService) FindFeeds(ctx context.Context, filter firehose.FeedFilter) ([]*firehose.Feed, int, error) {
	var (
		where []string
		args  []any
	)
	if filter.ID != nil {
		where = append(where, "id = ?")
		args = append(args, *filter.ID)
	}
	if filter.URL != nil {
		where = append(where, "url = ?")
		args = append(args, *filter.URL)
	}
	if filter.DueOnly {
		where = append(where, "(next_earliest IS NULL OR next_earliest <= ?)")
		args = append(args, time.Now().UTC())
	}
	// Categories share a column, so match them here.

	q := `SELECT id, url, canonical_url, settings_key, title, categories, etag, last_modified,
	             fail_count, last_status, last_error, last_success, last_fetched, next_earliest, asked_interval
	      FROM feed`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY id"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, firehose.Errorf(firehose.EINTERNAL, "sqlite: find feeds: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var feeds []*firehose.Feed
	for rows.Next() {
		f, err := s.scanFeed(rows)
		if err != nil {
			return nil, 0, err
		}
		if filter.Category != nil && !firehose.ContainsCategory(f.Categories, *filter.Category) {
			continue
		}
		feeds = append(feeds, f)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, firehose.Errorf(firehose.EINTERNAL, "sqlite: iterate feeds: %v", err)
	}

	total := len(feeds)
	feeds = page(feeds, filter.Offset, filter.Limit)
	return feeds, total, nil
}

// FindFeedByURL implements firehose.FeedService.
func (s *FeedService) FindFeedByURL(ctx context.Context, url string) (*firehose.Feed, error) {
	feeds, _, err := s.FindFeeds(ctx, firehose.FeedFilter{URL: &url})
	if err != nil {
		return nil, err
	}
	if len(feeds) == 0 {
		return nil, firehose.Errorf(firehose.ENOTFOUND, "feed %q not found", firehose.PublicURL(url))
	}
	return feeds[0], nil
}

// SyncFeeds implements firehose.FeedService. A feed keeps its fetch state, even
// when its configured URL changes to the address it redirected to.
func (s *FeedService) SyncFeeds(ctx context.Context, feeds []*firehose.Feed) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: begin sync: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Stored feeds: URL -> remembered redirect target.
	existing := map[string]string{}
	var stored []string // the same URLs, oldest row first
	rows, err := tx.QueryContext(ctx, `SELECT url, canonical_url FROM feed ORDER BY id`)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: read existing feeds: %v", err)
	}
	for rows.Next() {
		var u, canonical string
		if err := rows.Scan(&u, &canonical); err != nil {
			_ = rows.Close()
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: scan existing url: %v", err)
		}
		existing[u] = canonical
		stored = append(stored, u)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: iterate existing feeds: %v", err)
	}

	configured := map[string]bool{}
	for _, f := range feeds {
		configured[f.URL] = true
	}

	// A URL changed to the feed's redirect target is still the same feed, so rename
	// the row. If several feeds moved to one address, the oldest row takes it.
	for _, old := range stored {
		canonical := existing[old]
		if configured[old] || !configured[canonical] {
			continue
		}
		if _, taken := existing[canonical]; taken {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE feed SET url = ?, canonical_url = '' WHERE url = ?`, canonical, old,
		); err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: rename feed %s: %v", firehose.PublicURL(old), err)
		}
		delete(existing, old)
		existing[canonical] = ""
	}

	for _, f := range feeds {
		cats := strings.Join(f.Categories, categorySep)
		if _, ok := existing[f.URL]; ok {
			// Leave the fetch state alone, and the title too unless the config sets one:
			// the stored title is the feed's own.
			if f.Title != "" {
				if _, err := tx.ExecContext(ctx,
					`UPDATE feed SET title = ?, categories = ? WHERE url = ?`,
					f.Title, cats, f.URL,
				); err != nil {
					return firehose.Errorf(firehose.EINTERNAL, "sqlite: update feed %s: %v", firehose.PublicURL(f.URL), err)
				}
			} else {
				if _, err := tx.ExecContext(ctx,
					`UPDATE feed SET categories = ? WHERE url = ?`,
					cats, f.URL,
				); err != nil {
					return firehose.Errorf(firehose.EINTERNAL, "sqlite: update feed %s: %v", firehose.PublicURL(f.URL), err)
				}
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO feed (url, title, categories) VALUES (?, ?, ?)`,
				f.URL, f.Title, cats,
			); err != nil {
				return firehose.Errorf(firehose.EINTERNAL, "sqlite: insert feed %s: %v", firehose.PublicURL(f.URL), err)
			}
		}
	}

	// Remove feeds no longer configured; their items go with them.
	for u := range existing {
		if !configured[u] {
			if _, err := tx.ExecContext(ctx, `DELETE FROM feed WHERE url = ?`, u); err != nil {
				return firehose.Errorf(firehose.EINTERNAL, "sqlite: delete feed %s: %v", firehose.PublicURL(u), err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: commit sync: %v", err)
	}
	return nil
}

// UpdateFeed implements firehose.FeedService.
func (s *FeedService) UpdateFeed(ctx context.Context, id int64, upd firehose.FeedUpdate) (*firehose.Feed, error) {
	var (
		set  []string
		args []any
	)
	if upd.CanonicalURL != nil {
		set = append(set, "canonical_url = ?")
		args = append(args, *upd.CanonicalURL)
	}
	if upd.SettingsKey != nil {
		set = append(set, "settings_key = ?")
		args = append(args, *upd.SettingsKey)
	}
	if upd.Title != nil {
		set = append(set, "title = ?")
		args = append(args, *upd.Title)
	}
	if upd.ETag != nil {
		set = append(set, "etag = ?")
		args = append(args, *upd.ETag)
	}
	if upd.LastModified != nil {
		set = append(set, "last_modified = ?")
		args = append(args, *upd.LastModified)
	}
	if upd.FailCount != nil {
		set = append(set, "fail_count = ?")
		args = append(args, *upd.FailCount)
	}
	if upd.LastStatus != nil {
		set = append(set, "last_status = ?")
		args = append(args, *upd.LastStatus)
	}
	if upd.LastError != nil {
		set = append(set, "last_error = ?")
		args = append(args, *upd.LastError)
	}
	if upd.LastSuccess != nil {
		set = append(set, "last_success = ?")
		args = append(args, nullTime(*upd.LastSuccess))
	}
	if upd.LastFetched != nil {
		set = append(set, "last_fetched = ?")
		args = append(args, nullTime(*upd.LastFetched))
	}
	if upd.NextEarliest != nil {
		set = append(set, "next_earliest = ?")
		args = append(args, nullTime(*upd.NextEarliest))
	}
	if upd.AskedInterval != nil {
		set = append(set, "asked_interval = ?")
		args = append(args, int64(*upd.AskedInterval/time.Second))
	}

	if len(set) == 0 {
		return s.findFeedByID(ctx, id)
	}

	args = append(args, id)
	q := "UPDATE feed SET " + strings.Join(set, ", ") + " WHERE id = ?"
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: update feed %d: %v", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, firehose.Errorf(firehose.ENOTFOUND, "feed id %d not found", id)
	}
	return s.findFeedByID(ctx, id)
}

func (s *FeedService) findFeedByID(ctx context.Context, id int64) (*firehose.Feed, error) {
	feeds, _, err := s.FindFeeds(ctx, firehose.FeedFilter{ID: &id})
	if err != nil {
		return nil, err
	}
	if len(feeds) == 0 {
		return nil, firehose.Errorf(firehose.ENOTFOUND, "feed id %d not found", id)
	}
	return feeds[0], nil
}

// scanFeed reads one feed row.
func (s *FeedService) scanFeed(rows *sql.Rows) (*firehose.Feed, error) {
	var (
		f            firehose.Feed
		cats         string
		lastSuccess  sql.NullTime
		lastFetched  sql.NullTime
		nextEarliest sql.NullTime
		asked        int64
	)
	if err := rows.Scan(
		&f.ID, &f.URL, &f.CanonicalURL, &f.SettingsKey, &f.Title, &cats, &f.ETag, &f.LastModified,
		&f.FailCount, &f.LastStatus, &f.LastError, &lastSuccess, &lastFetched, &nextEarliest, &asked,
	); err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: scan feed: %v", err)
	}
	f.Categories = decodeCategories(cats)
	f.LastSuccess = s.db.scanTime(lastSuccess)
	f.LastFetched = s.db.scanTime(lastFetched)
	f.NextEarliest = s.db.scanTime(nextEarliest)
	f.AskedInterval = time.Duration(asked) * time.Second
	return &f, nil
}
