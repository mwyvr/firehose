package feed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/cascadia"
	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

// fetchOne fetches a single feed and classifies the outcome. It reads in the
// order the design describes the fetch: isolate (panic -> EPANIC), serialize
// per host, build a polite request, follow redirects while tracking
// permanence, dispatch on status, parse, convert, persist validators.
// Every early return carries a classified FeedUpdate; per-feed failure never
// escapes to the run.
func (f *Fetcher) fetchOne(ctx context.Context, fd *firehose.Feed) (res result) {
	res.feed = fd
	defer func() {
		if p := recover(); p != nil {
			res.items = nil
			res.upd = f.failure(fd, firehose.EPANIC)
			res.err = firehose.Errorf(firehose.EPANIC, "panic: %v", p)
		}
	}()

	if firehose.IsLocalFeed(fd.URL) {
		return f.fetchLocal(fd)
	}

	defer f.lockHost(fetchURL(fd))()

	req, err := f.buildRequest(ctx, fd)
	if err != nil {
		res.upd = f.failure(fd, firehose.EINVALID)
		res.err = err
		return res
	}

	resp, redirect, err := doFollow(f.client, req)
	if err != nil {
		res.upd = f.failure(fd, classifyNetErr(err))
		res.err = err
		return res
	}
	defer drainClose(resp)

	now := f.Now()

	switch {
	case resp.StatusCode == http.StatusNotModified:
		// Unchanged: a successful contact. Reset failure state, stamp the
		// fetch; LastSuccess (last fetch that produced items) is untouched.
		res.upd = success(now, false)
		persistRedirect(&res.upd, fd, redirect.allPermanent, redirect.finalURL)
		return res

	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		res.upd = f.failure(fd, firehose.ENOTFOUND)
		forgetRedirect(&res.upd, fd)
		res.err = firehose.Errorf(firehose.ENOTFOUND, "HTTP %d", resp.StatusCode)
		return res

	case resp.StatusCode < 200 || resp.StatusCode > 299:
		res.upd = f.failure(fd, firehose.EINTERNAL)
		res.err = firehose.Errorf(firehose.EINTERNAL, "HTTP %d", resp.StatusCode)
		return res
	}

	body := &trackedReader{r: resp.Body}
	parsed, err := newParser().Parse(io.LimitReader(body, maxBodyBytes))
	if err != nil {
		code := firehose.EPARSE
		switch {
		case body.err != nil: // the transfer failed, not the document
			code, err = classifyNetErr(body.err), body.err
		case body.n >= maxBodyBytes:
			err = fmt.Errorf("body exceeds %d MiB: %w", maxBodyBytes>>20, err)
		}
		res.upd = f.failure(fd, code)
		res.err = err
		return res
	}

	strip, err := compileStrip(fd.StripSelectors)
	if err != nil {
		res.upd = f.failure(fd, firehose.EINVALID)
		res.err = err
		return res
	}

	base := redirect.finalURL // where the document actually came from
	if base == "" {
		base = fetchURL(fd)
	}
	f.accept(&res, parsed, base, now, strip)
	persistRedirect(&res.upd, fd, redirect.allPermanent, redirect.finalURL)
	persistValidators(&res.upd, resp)
	return res
}

// newParser leaves out gofeed's own search for a lead image in the raw content,
// which finds the ones removed from it.
func newParser() *gofeed.Parser {
	p := gofeed.NewParser()
	p.RSSTranslator = &gofeed.DefaultRSSTranslator{DisableContentImageScan: true}
	return p
}

// trackedReader remembers how much was read and why reading stopped, which the
// parser's own error does not say.
type trackedReader struct {
	r   io.Reader
	n   int64
	err error
}

func (t *trackedReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if err != nil && err != io.EOF {
		t.err = err
	}
	return n, err
}

// accept fills res from a parsed document: its items, a successful update, and
// whether the items replace what is stored. A document without entries is no
// basis for replacing anything, so the full fetch stays due.
func (f *Fetcher) accept(res *result, parsed *gofeed.Feed, base string, now time.Time, strip []cascadia.SelectorGroup) {
	fd := res.feed
	// base ends up in published links, so it must not carry credentials.
	res.items = f.convert(fd, firehose.PublicURL(base), parsed, now, strip)
	res.upd = success(now, len(res.items) > 0)
	key := f.settingsKey(fd)
	changed := key != fd.SettingsKey
	persistSelfTitle(&res.upd, fd, parsed, changed)
	if changed && len(parsed.Items) > 0 {
		res.upd.SettingsKey = &key
		if res.replace = replacesItems(fd.SettingsKey, key); res.replace {
			res.listed = listedIdentities(parsed)
		}
	}
}

// retryConfiguredAfter is how many consecutive failures of a remembered
// redirect target it takes before the configured URL gets every other turn.
const retryConfiguredAfter = 3

// tryConfigured reports whether this attempt bypasses the remembered target.
func tryConfigured(fd *firehose.Feed) bool {
	return fd.CanonicalURL != "" && fd.FailCount >= retryConfiguredAfter && fd.FailCount%2 == 1
}

// fetchURL is the address to request: the remembered redirect target when
// there is one and it is not failing, else the configured URL.
func fetchURL(fd *firehose.Feed) string {
	if fd.CanonicalURL != "" && !tryConfigured(fd) {
		return fd.CanonicalURL
	}
	return fd.URL
}

// lockHost serializes fetches per host when configured (politeness: never
// two concurrent requests to one origin). It returns the unlock func; a
// no-op when serialization is off or the URL is unparseable.
func (f *Fetcher) lockHost(rawURL string) func() {
	if !f.cfg.Fetch.PerHostSerial {
		return func() {}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return func() {}
	}
	mu, _ := f.hostLocks.LoadOrStore(strings.ToLower(u.Host), &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

// credentialHeaders are the ones net/http drops on a cross-site redirect.
var credentialHeaders = map[string]bool{
	"Authorization": true, "Cookie": true, "Cookie2": true,
	"Proxy-Authorization": true, "Proxy-Authenticate": true, "Www-Authenticate": true,
}

// sameSite reports whether to is on configured's host or a subdomain of it.
func sameSite(configured string, to *url.URL) bool {
	from, err := url.Parse(configured)
	if err != nil {
		return false
	}
	a, b := strings.ToLower(from.Hostname()), strings.ToLower(to.Hostname())
	return a == b || strings.HasSuffix(b, "."+a)
}

// buildFeedRequest assembles the polite GET shared by fetches and probes:
// global or per-feed User-Agent, Accept, Accept-Language, per-feed header
// overrides.
func buildFeedRequest(ctx context.Context, fetch firehose.FetchConfig, fd *firehose.Feed) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL(fd), nil)
	if err != nil {
		return nil, err
	}
	ua := fetch.UserAgent
	if fd.UserAgent != "" {
		ua = fd.UserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", acceptHeader)
	if al := fetch.AcceptLanguage; al != "" {
		req.Header.Set("Accept-Language", al)
	}
	// A remembered redirect may lead to another site. Credentials meant for the
	// configured one stay behind, as they do when the redirect is followed.
	trusted := sameSite(fd.URL, req.URL)
	for k, v := range fd.Headers {
		if !trusted && credentialHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

// buildRequest adds the cache validators to the shared request, unless the
// stored items were produced with other settings and a 304 would be no use.
func (f *Fetcher) buildRequest(ctx context.Context, fd *firehose.Feed) (*http.Request, error) {
	req, err := buildFeedRequest(ctx, f.cfg.Fetch, fd)
	if err != nil {
		return nil, err
	}
	// Nor are the target's validators any use to the configured URL.
	if fd.SettingsKey != f.settingsKey(fd) || tryConfigured(fd) {
		return req, nil
	}
	if fd.ETag != "" {
		req.Header.Set("If-None-Match", fd.ETag)
	}
	if fd.LastModified != "" {
		req.Header.Set("If-Modified-Since", fd.LastModified)
	}
	return req, nil
}

// redirectHop is one followed redirect.
type redirectHop struct {
	Status int
	To     string
}

// redirectTrace records what following redirects learned: hops in order,
// the final URL, and whether every hop was permanent (301/308) — only an
// end-to-end permanent chain justifies persisting the new URL.
type redirectTrace struct {
	allPermanent bool
	finalURL     string
	hops         []redirectHop
}

// doFollow performs the request with a copy of base whose redirect hook
// fills the trace.
func doFollow(base *http.Client, req *http.Request) (*http.Response, redirectTrace, error) {
	trace := redirectTrace{allPermanent: true}
	client := *base
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		switch req.Response.StatusCode {
		case http.StatusMovedPermanently, http.StatusPermanentRedirect:
			// still permanent
		default:
			trace.allPermanent = false
		}
		trace.finalURL = req.URL.String()
		trace.hops = append(trace.hops, redirectHop{Status: req.Response.StatusCode, To: req.URL.String()})
		return nil
	}
	resp, err := client.Do(req)
	return resp, trace, err
}

// drainClose drains a little of the body before closing so the connection
// can be reused, then closes it.
func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}

// persistValidators stores the response's conditional-GET validators
// (including empty values: a feed that stops sending an ETag clears it).
func persistValidators(upd *firehose.FeedUpdate, resp *http.Response) {
	etag := resp.Header.Get("ETag")
	lastMod := resp.Header.Get("Last-Modified")
	upd.ETag = &etag
	upd.LastModified = &lastMod
}

// persistSelfTitle keeps the stored title current with the feed's own, unless
// config overrides it. A blank one counts only after a settings change, which
// may have removed an override.
func persistSelfTitle(upd *firehose.FeedUpdate, fd *firehose.Feed, parsed *gofeed.Feed, changed bool) {
	if fd.Title == "" && (parsed.Title != "" || changed) {
		title := plainTitle(parsed.Title)
		upd.Title = &title
	}
}

// success builds the update for a successful contact: failures reset,
// fetch stamped, backoff cleared. producedItems gates LastSuccess: only
// fetches that yielded storable items stamp it (a 304 or a fully gated
// parse does not).
func success(now time.Time, producedItems bool) firehose.FeedUpdate {
	zero := 0
	empty := ""
	var noBackoff time.Time // zero => stored NULL => always due
	upd := firehose.FeedUpdate{
		FailCount:    &zero,
		LastStatus:   &empty,
		LastFetched:  &now,
		NextEarliest: &noBackoff,
	}
	if producedItems {
		upd.LastSuccess = &now
	}
	return upd
}

// failure builds the feed update for a failed fetch/parse: increment the
// consecutive-failure count and gate the next attempt with exponential
// backoff (1h, 2h, 4h, ... capped at maxBackoff).
func (f *Fetcher) failure(fd *firehose.Feed, code string) firehose.FeedUpdate {
	now := f.Now()
	fails := fd.FailCount + 1
	next := now.Add(backoff(fails))
	return firehose.FeedUpdate{
		FailCount:    &fails,
		LastStatus:   &code,
		LastFetched:  &now,
		NextEarliest: &next,
	}
}

// persistRedirect remembers the final URL when every redirect hop was
// permanent. The configured URL itself is never changed.
func persistRedirect(upd *firehose.FeedUpdate, fd *firehose.Feed, allPermanent bool, finalURL string) {
	if tryConfigured(fd) {
		// The configured URL answered where the target had not.
		target := ""
		if allPermanent && finalURL != fd.URL {
			target = finalURL
		}
		upd.CanonicalURL = &target
		return
	}
	if allPermanent && finalURL != "" && finalURL != fetchURL(fd) {
		upd.CanonicalURL = &finalURL
	}
}

// forgetRedirect drops a remembered target that has gone away, so the next
// attempt starts again from the configured URL. The validators belonged to
// the target and go with it.
func forgetRedirect(upd *firehose.FeedUpdate, fd *firehose.Feed) {
	if fd.CanonicalURL == "" || tryConfigured(fd) {
		return // a failing configured URL says nothing about the target
	}
	none := ""
	upd.CanonicalURL = &none
	upd.ETag = &none
	upd.LastModified = &none
}

// backoff computes the exponential delay for the nth consecutive failure.
func backoff(fails int) time.Duration {
	if fails < 1 {
		fails = 1
	}
	shift := min(fails-1, 5)
	d := min(time.Hour<<uint(shift), maxBackoff)
	return d
}

// classifyNetErr maps transport errors to status codes: timeouts are
// ETIMEOUT, everything else EINTERNAL.
func classifyNetErr(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return firehose.ETIMEOUT
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return firehose.ETIMEOUT
	}
	return firehose.EINTERNAL
}

// skipByFilters applies the per-feed keyword filters: exclude drops an item
// whose title or text matches any keyword; a non-empty include keeps only
// matching items. Matching is case-insensitive substring — the config answer
// to rawdog kill-file plugins; anything fancier is exec-hook territory.

// hideCredentials strips the user name and password from the address the HTTP
// client quotes in err.
func hideCredentials(err error) {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = firehose.PublicURL(ue.URL)
	}
}
