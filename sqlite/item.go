package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/kid/v2"
)

// ItemService is the SQLite-backed firehose.ItemService.
type ItemService struct {
	db *DB
}

// NewItemService constructs an ItemService over db.
func NewItemService(db *DB) *ItemService { return &ItemService{db: db} }

var _ firehose.ItemService = (*ItemService)(nil)

// FindItems returns items matching filter, newest-first (published desc, then
// id desc as a stable tiebreaker for deterministic output), and the total
// count before offset/limit.
//
// Category selection joins feed.categories. Because categories are stored as a
// newline-joined TEXT column, category matching is done in Go after scanning;
// the display window is applied in SQL (it is the selective predicate).
func (s *ItemService) FindItems(ctx context.Context, filter firehose.ItemFilter) ([]*firehose.Item, int, error) {
	var (
		where []string
		args  []any
	)
	if !filter.Since.IsZero() {
		where = append(where, "i.published >= ?")
		args = append(args, filter.Since.UTC())
	}
	if filter.FeedID != 0 {
		where = append(where, "i.feed_id = ?")
		args = append(args, filter.FeedID)
	}

	q := `SELECT i.id, i.feed_id, i.guid, i.title, i.url, i.author,
	             i.published, i.body_html, i.summary_html, i.lead_image,
	             i.full_content, i.word_count, i.fetched_at,
	             f.categories
	      FROM item i
	      JOIN feed f ON f.id = i.feed_id`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	// Deterministic ordering: newest first, id as tiebreaker.
	q += " ORDER BY i.published DESC, i.id DESC"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, 0, firehose.Errorf(firehose.EINTERNAL, "sqlite: find items: %v", err)
	}
	// for golangci-lint
	defer func() { _ = rows.Close() }()

	wantCats := filter.Categories // empty => ALL river (match everything)
	var items []*firehose.Item
	for rows.Next() {
		it, cats, err := s.scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		if len(wantCats) > 0 && !firehose.CategoriesIntersect(cats, wantCats) {
			continue
		}
		it.Categories = cats
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, firehose.Errorf(firehose.EINTERNAL, "sqlite: iterate items: %v", err)
	}

	total := len(items)
	items = page(items, filter.Offset, filter.Limit)
	return items, total, nil
}

// UpsertItems inserts new items and updates changed ones, keyed by
// (feed_id, guid). Existing rows keep their kid.ID so IDs stay stable across
// runs (id.Time() and deterministic ordering both depend on this). Items with
// a zero ID are assigned a fresh kid.ID on insert.
func (s *ItemService) UpsertItems(ctx context.Context, items []*firehose.Item) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: begin upsert: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := upsertItems(ctx, tx, items); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: commit upsert: %v", err)
	}
	return nil
}

// ReplaceItems swaps everything stored for one feed for items, in a single
// transaction.
func (s *ItemService) ReplaceItems(ctx context.Context, feedID int64, items []*firehose.Item) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: begin replace: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	items, err = keepFirstSeen(ctx, tx, feedID, items)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item WHERE feed_id = ?`, feedID); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: replace items of feed %d: %v", feedID, err)
	}
	if err := upsertItems(ctx, tx, items); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: commit replace: %v", err)
	}
	return nil
}

// keepFirstSeen returns items with each undated one carrying the publish time
// already stored for it.
func keepFirstSeen(ctx context.Context, tx *sql.Tx, feedID int64, items []*firehose.Item) ([]*firehose.Item, error) {
	out := make([]*firehose.Item, len(items))
	for i, it := range items {
		out[i] = it
		if !it.Undated {
			continue
		}
		var seen time.Time
		err := tx.QueryRowContext(ctx,
			`SELECT published FROM item WHERE feed_id = ? AND guid = ?`, feedID, it.GUID).Scan(&seen)
		switch err {
		case nil:
			kept := *it
			kept.Published = seen
			out[i] = &kept
		case sql.ErrNoRows:
		default:
			return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: first seen %s: %v", it.GUID, err)
		}
	}
	return out, nil
}

func upsertItems(ctx context.Context, tx *sql.Tx, items []*firehose.Item) error {
	// Look up an existing id for a (feed_id, guid) so we preserve it.
	findStmt, err := tx.PrepareContext(ctx,
		`SELECT id FROM item WHERE feed_id = ? AND guid = ?`)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: prepare find: %v", err)
	}
	defer func() { _ = findStmt.Close() }()

	// ON CONFLICT updates content columns but never id or published:
	// identity and first-seen publish time are stable across re-fetches.
	upStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO item
		    (id, feed_id, guid, title, url, author, published, body_html,
		     summary_html, lead_image, full_content, word_count, fetched_at, undated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(feed_id, guid) DO UPDATE SET
		    title        = excluded.title,
		    url          = excluded.url,
		    author       = excluded.author,
		    body_html    = excluded.body_html,
		    summary_html = excluded.summary_html,
		    lead_image   = excluded.lead_image,
		    full_content = excluded.full_content,
		    word_count   = excluded.word_count,
		    fetched_at   = excluded.fetched_at,
		    undated      = excluded.undated`)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "sqlite: prepare upsert: %v", err)
	}
	defer func() { _ = upStmt.Close() }()

	for _, it := range items {
		id := it.ID
		if id.IsNil() {
			// Reuse an existing id for this (feed_id, guid) if present, else mint.
			var existing string
			err := findStmt.QueryRowContext(ctx, it.FeedID, it.GUID).Scan(&existing)
			switch err {
			case nil:
				parsed, perr := kid.Parse(existing)
				if perr != nil {
					return firehose.Errorf(firehose.EINTERNAL,
						"sqlite: bad stored id %q: %v", existing, perr)
				}
				id = parsed
			case sql.ErrNoRows:
				id = kid.New()
			default:
				return firehose.Errorf(firehose.EINTERNAL, "sqlite: lookup item id: %v", err)
			}
		}

		fullContent := 0
		if it.FullContent {
			fullContent = 1
		}

		if _, err := upStmt.ExecContext(
			ctx,
			id.String(), it.FeedID, it.GUID, it.Title, it.URL, it.Author,
			it.Published.UTC(), it.BodyHTML, it.SummaryHTML, it.LeadImage,
			fullContent, it.WordCount, it.FetchedAt.UTC(), it.Undated,
		); err != nil {
			return firehose.Errorf(firehose.EINTERNAL, "sqlite: upsert item %s: %v", it.GUID, err)
		}
		it.ID = id // reflect the resolved id back to the caller
	}
	return nil
}

// PurgeExpired deletes items published before olderThan (the cache-retention
// cutoff, distinct from and older than the display window). Returns the count
// removed.
func (s *ItemService) PurgeExpired(ctx context.Context, olderThan time.Time) (int, error) {
	// An undated entry stays while the feed's latest document lists it, or it
	// would come back as new.
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM item WHERE published < ? AND (undated = 0 OR
		     fetched_at < (SELECT last_success FROM feed WHERE feed.id = item.feed_id))`,
		olderThan.UTC())
	if err != nil {
		return 0, firehose.Errorf(firehose.EINTERNAL, "sqlite: purge: %v", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// scanItem reads one item row plus its feed's categories column.
func (s *ItemService) scanItem(rows *sql.Rows) (*firehose.Item, []string, error) {
	var (
		it          firehose.Item
		idStr       string
		published   time.Time
		fetchedAt   time.Time
		fullContent int
		cats        string
	)
	if err := rows.Scan(
		&idStr, &it.FeedID, &it.GUID, &it.Title, &it.URL, &it.Author,
		&published, &it.BodyHTML, &it.SummaryHTML, &it.LeadImage,
		&fullContent, &it.WordCount, &fetchedAt,
		&cats,
	); err != nil {
		return nil, nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: scan item: %v", err)
	}
	id, err := kid.Parse(idStr)
	if err != nil {
		return nil, nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: bad item id %q: %v", idStr, err)
	}
	it.ID = id
	it.Published = published.In(s.db.loc)
	it.FetchedAt = fetchedAt.In(s.db.loc)
	it.FullContent = fullContent != 0
	return &it, decodeCategories(cats), nil
}

// ItemStats implements firehose.ItemService.
func (s *ItemService) ItemStats(ctx context.Context) ([]firehose.ItemStat, error) {
	rows, err := s.db.QueryContext(ctx,
		// Skip five-digit years, which do not scan; purge then removes them.
		`SELECT feed_id, published FROM item WHERE published GLOB '[0-9][0-9][0-9][0-9]-*'`)
	if err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: item stats: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var stats []firehose.ItemStat
	for rows.Next() {
		var st firehose.ItemStat
		if err := rows.Scan(&st.FeedID, &st.Published); err != nil {
			return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: item stats scan: %v", err)
		}
		stats = append(stats, st)
	}
	if err := rows.Err(); err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "sqlite: item stats rows: %v", err)
	}
	return stats, nil
}
