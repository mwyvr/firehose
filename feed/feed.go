// Package feed fetches feeds and turns their entries into items.
//
// Workers fetch several feeds at once; one goroutine does all the storing. A feed
// that fails, or even panics, is recorded and retried later, after 1 hour, then 2,
// up to 24. It never stops the others.
//
// Fetching is polite: it asks only for changes, fetches one feed at a time from a
// host, and says who it is. Each body goes through, in this order:
//
//	strip and sanitize -> typography -> highlighting -> filters
//
// Filters, selectors, and request overrides aren't in the cache; Run adds them to
// the stored feeds from the config.
package feed

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mwyvr/firehose"
)

// maxBodyBytes is the most of a response that is read.
const maxBodyBytes = 10 << 20 // 10 MiB

// maxBackoff is the longest wait after repeated failures.
const maxBackoff = 24 * time.Hour

// acceptHeader goes with every request. Go sends none, which some CDNs reject.
const acceptHeader = "application/rss+xml, application/atom+xml, application/feed+json, application/xml;q=0.9, text/xml;q=0.8, */*;q=0.5"

// Fetcher fetches the feeds that are due.
type Fetcher struct {
	Log   io.Writer // a line per failed feed; by default, nowhere
	cfg   *firehose.Config
	feeds firehose.FeedService
	items firehose.ItemService

	client *http.Client

	// Now can be replaced in tests.
	Now func() time.Time

	// Force fetches every feed, due or not.
	Force bool

	// Only, when set, is the URL of the one feed to fetch, due or not.
	Only string

	hostLocks sync.Map // host -> *sync.Mutex
}

// NewFetcher returns a Fetcher.
func NewFetcher(cfg *firehose.Config, feeds firehose.FeedService, items firehose.ItemService) *Fetcher {
	return &Fetcher{
		Log:    io.Discard,
		cfg:    cfg,
		feeds:  feeds,
		items:  items,
		client: newHTTPClient(cfg.Fetch),
		Now:    time.Now,
	}
}

// newHTTPClient returns a client that speaks only HTTP/1.1. Some CDNs, cbc.ca's
// among them, recognize Go's HTTP/2 and reset the connection.
func newHTTPClient(fetch firehose.FetchConfig) *http.Client {
	tr := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		ForceAttemptHTTP2: false,
		// This, empty but not nil, is how HTTP/2 is turned off.
		TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	if fetch.PerHostSerial {
		tr.MaxConnsPerHost = 1 // lockHost covers only where a fetch starts, not redirects
	}
	return &http.Client{
		Timeout:   fetch.Timeout.D(),
		Transport: tr,
	}
}

// result is the outcome of one fetch, good or bad.
type result struct {
	feed  *firehose.Feed
	items []*firehose.Item
	upd   firehose.FeedUpdate
	err   error // for the log

	wait    time.Duration // the site asked for this long a wait
	blocked bool          // stopped by Cloudflare, which tends to pass

	replace bool                // items replace what is stored for the feed
	listed  map[string][]string // the document's GUIDs by hostless form, when replacing
}

// Run fetches the feeds that are due and stores what they bring. A failed fetch is
// recorded with the feed; the error returned is about storing.
func (f *Fetcher) Run(ctx context.Context) error {
	// Force still sends conditional requests, so unchanged feeds cost little.
	filter := firehose.FeedFilter{DueOnly: !f.Force}
	if f.Only != "" {
		filter = firehose.FeedFilter{URL: f.Only}
	}
	due, err := f.feeds.FindFeeds(ctx, filter)
	if err != nil {
		return err
	}
	if len(due) == 0 {
		return nil
	}

	// The cache doesn't hold these settings, so add them to the stored feeds.
	confByURL := f.cfg.FeedConfByURL()
	for _, fd := range due {
		if fc, ok := confByURL[fd.URL]; ok {
			fd.CurrentOnly = fc.CurrentOnly
			fd.Fields = fc.Fields
			fd.Exclude = fc.Exclude
			fd.Include = fc.Include
			fd.StripSelectors = fc.StripSelectors
			fd.UserAgent = fc.UserAgent
			fd.Headers = fc.Headers
			fd.FetchEvery = fc.FetchEvery.D()
			fd.RewriteHost = fc.RewriteHost
			fd.IncludeURL = fc.IncludeURL
			fd.Timezone = fc.Timezone
			fd.ExcludeURL = fc.ExcludeURL
			fd.Title = fc.Title // empty: follow the feed's own title
		}
	}

	workers := min(max(f.cfg.Fetch.Concurrency, 1), len(due))

	jobs := make(chan *firehose.Feed)
	results := make(chan result)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for fd := range jobs {
				results <- f.fetchOne(ctx, fd)
			}
		})
	}
	go func() {
		defer close(jobs)
		for _, fd := range due {
			select {
			case jobs <- fd:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	// All storing happens here, on one goroutine.
	var firstErr error
	for res := range results {
		if res.err != nil {
			hideCredentials(res.err)
			_, _ = fmt.Fprintf(f.Log, "fetch failed: %s: %v\n", firehose.PublicURL(res.feed.URL), res.err)
		}
		if err := f.writeItems(ctx, res); err != nil {
			_, _ = fmt.Fprintf(f.Log, "cache write: %s: %v\n", firehose.PublicURL(res.feed.URL), err)
			if firstErr == nil {
				firstErr = err
			}
			// Recording success now would save the validators, and a 304 would
			// then hide the lost items. Leave the feed as it was.
			continue
		}
		f.schedule(&res)
		if err := f.feeds.UpdateFeed(ctx, res.feed.ID, res.upd); err != nil {
			_, _ = fmt.Fprintf(f.Log, "cache write: %s: %v\n", firehose.PublicURL(res.feed.URL), err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (f *Fetcher) writeItems(ctx context.Context, res result) error {
	if res.replace && (res.feed.CurrentOnly || strings.HasSuffix(res.feed.SettingsKey, currentOnlyKey)) {
		return f.items.ReplaceItems(ctx, res.feed.ID, res.items)
	}
	if res.replace {
		kept, err := f.unlistedItems(ctx, res)
		if err != nil {
			return err
		}
		return f.items.ReplaceItems(ctx, res.feed.ID, append(res.items, kept...))
	}
	if len(res.items) == 0 {
		return nil
	}
	return f.items.UpsertItems(ctx, res.items)
}

// CheckConfig checks that the feeds' strip_selectors compile.
func CheckConfig(cfg *firehose.Config) error {
	for _, fc := range cfg.Feeds {
		if _, err := compileStrip(fc.StripSelectors); err != nil {
			return firehose.Errorf(firehose.EINVALID,
				"feed %s: strip_selectors: %v", firehose.PublicURL(fc.URL), err)
		}
	}
	return nil
}
