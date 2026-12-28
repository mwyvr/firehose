package firehose

import (
	"context"
	"time"

	"github.com/mwyvr/kid/v2"
)

// Item is one feed entry, sanitized and ready to publish.
type Item struct {
	ID     kid.ID
	FeedID int64
	GUID   string // identifies the entry within its feed

	Title  string
	URL    string // may be empty
	Author string

	Published time.Time

	// BodyHTML is the whole story if FullContent is true, else a teaser.
	BodyHTML string

	// SummaryHTML is the feed's own summary, when it sent one besides the body.
	// Excerpts prefer it.
	SummaryHTML string

	// LeadImage is the story's first image, for excerpt_image = "lead".
	LeadImage string

	// FullContent reports whether the feed sent the whole story.
	FullContent bool

	// WordCount is for the reading time.
	WordCount int

	FetchedAt time.Time

	// Undated marks an entry without a usable date: Published is then when it
	// was first seen, and the cache must not forget that while the feed still
	// lists it.
	Undated bool

	// Categories are the feed's, filled in by FindItems.
	Categories []string
}

// ReadingTime estimates the time to read the item, in whole minutes, at least one.
func (it *Item) ReadingTime() time.Duration {
	const wpm = 220
	mins := max((it.WordCount+wpm-1)/wpm, 1)
	return time.Duration(mins) * time.Minute
}

// HasLink reports whether the item links anywhere.
func (it *Item) HasLink() bool { return it.URL != "" }

// ItemStat is what the health page needs to know of an item.
type ItemStat struct {
	FeedID    int64
	Published time.Time
}

// ItemFilter selects a page's items.
type ItemFilter struct {
	// Categories selects items in any of these. Empty selects all.
	Categories []string

	// Since leaves out older items. Zero leaves out none.
	Since time.Time

	// FeedID selects one feed's items. Zero selects every feed's.
	FeedID int64

	Limit  int
	Offset int
}

// ItemService stores items. The sqlite and mock packages implement it.
type ItemService interface {
	// FindItems returns the items matching filter, newest first and always in the
	// same order, and how many match in all.
	FindItems(ctx context.Context, filter ItemFilter) ([]*Item, int, error)

	// UpsertItems stores items, updating those with a known FeedID and GUID. IDs and
	// publish times stay as first stored.
	UpsertItems(ctx context.Context, items []*Item) error

	// ReplaceItems swaps one feed's stored items for items, or changes nothing if it
	// fails.
	ReplaceItems(ctx context.Context, feedID int64, items []*Item) error

	// ItemStats returns an ItemStat for every stored item.
	ItemStats(ctx context.Context) ([]ItemStat, error)

	// PurgeExpired deletes items published before olderThan and returns how many. The
	// cache keeps items longer than pages show them, so that old ones published again
	// are recognized.
	PurgeExpired(ctx context.Context, olderThan time.Time) (int, error)
}
