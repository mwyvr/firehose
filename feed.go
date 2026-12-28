package firehose

import (
	"context"
	"time"
)

// Feed is a subscribed source and the state of fetching it.
type Feed struct {
	ID  int64  // cache key only; the URL is the feed's identity
	URL string // as configured, never rewritten

	// CanonicalURL is where a permanent redirect led, or "". Fetches go there;
	// everything else goes by URL.
	CanonicalURL string

	// Title is the configured title, else the feed's own.
	Title string

	// Categories are the sections the feed's items appear in. Without any, they are
	// only on the ALL river.
	Categories []string

	// From the config. Those marked "config" are not stored in the cache, so each run
	// adds them again.
	Body           string            // unused
	ExcerptImage   string            // unused
	Exclude        []string          // config
	RewriteHost    map[string]string // config: wrong host -> right host
	IncludeURL     []string          // config
	Timezone       string            // config: of dates that come without a zone
	ExcludeURL     []string          // config
	Include        []string          // config
	StripSelectors []string          // config

	// Config, for sites that refuse the usual request.
	UserAgent string
	Headers   map[string]string

	FetchEvery time.Duration // config: least time between fetches

	// SettingsKey identifies the settings the stored items were produced with.
	// When it no longer matches, the feed is fetched in full (see feed package).
	SettingsKey string

	// Sent back to the site, which then answers 304 if nothing changed.
	ETag         string
	LastModified string

	// How the last fetches went. LastStatus is one of the error codes, or "".
	FailCount    int
	LastStatus   string
	LastError    string    // why the last fetch failed or, if it did not, brought nothing
	LastSuccess  time.Time // last fetch that produced items
	LastFetched  time.Time
	NextEarliest time.Time // do not fetch before this: backoff, or fetch_every

	// AskedInterval is the time between fetches the feed itself asks for.
	AskedInterval time.Duration
}

// FeedFilter narrows FindFeeds. Zero values don't filter.
type FeedFilter struct {
	ID       *int64
	URL      *string
	Category *string

	// DueOnly leaves out feeds whose NextEarliest is still to come.
	DueOnly bool

	Offset int
	Limit  int
}

// FeedUpdate holds what a fetch changes. Nil fields stay as they are.
type FeedUpdate struct {
	CanonicalURL *string // "" forgets it
	SettingsKey  *string
	Title        *string
	ETag         *string
	LastModified *string
	FailCount    *int
	LastStatus   *string
	LastError    *string
	LastSuccess  *time.Time
	LastFetched  *time.Time
	NextEarliest *time.Time

	AskedInterval *time.Duration
}

// FeedService stores feeds. The sqlite and mock packages implement it.
type FeedService interface {
	// FindFeeds returns the feeds matching filter, and how many match in all.
	FindFeeds(ctx context.Context, filter FeedFilter) ([]*Feed, int, error)

	// FindFeedByURL returns the feed with the given URL, or an ENOTFOUND error.
	FindFeedByURL(ctx context.Context, url string) (*Feed, error)

	// SyncFeeds makes the stored feeds match the configured ones. Feeds no longer
	// configured go, along with their items.
	SyncFeeds(ctx context.Context, feeds []*Feed) error

	// UpdateFeed records the outcome of a fetch.
	UpdateFeed(ctx context.Context, id int64, upd FeedUpdate) (*Feed, error)
}
