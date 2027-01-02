package feed

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/cascadia"
	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/json"
	"github.com/mwyvr/firehose"
)

// fetchOne fetches one feed. Whatever happens, a panic included, comes back as a
// result.
func (f *Fetcher) fetchOne(ctx context.Context, fd *firehose.Feed) (res result) {
	res.feed = fd
	defer func() {
		if p := recover(); p != nil {
			res.items = nil
			res.err = firehose.Errorf(firehose.EPANIC, "panic: %v", p)
			res.upd = f.failure(fd, firehose.Errorf(firehose.EPANIC, "firehose crashed on this feed, see the log"))
		}
	}()

	if firehose.IsLocalFeed(fd.URL) {
		return f.fetchLocal(fd)
	}

	defer f.lockHost(fetchURL(fd))()

	fail := func(err error) result {
		res.upd, res.err = f.failure(fd, err), err
		return res
	}

	req, err := f.buildRequest(ctx, fd)
	if err != nil {
		// The cause can quote part of a password.
		return fail(firehose.Errorf(firehose.EINVALID, "unusable address"))
	}

	resp, redirect, err := doFollow(f.client, req, fd)
	if err != nil {
		return fail(err)
	}
	defer drainClose(resp)

	now := f.Now()
	res.wait = retryAfter(resp, now)

	switch {
	case resp.StatusCode == http.StatusNotModified:
		// Nothing new. LastSuccess stays: it is the last fetch that brought items.
		res.upd = unchanged(fd, now)
		persistRedirect(&res.upd, fd, redirect.allPermanent, redirect.finalURL)
		if redirect.allPermanent && redirect.finalURL != "" {
			// The validators were the old address's: "nothing new" may be wrong here.
			forgetValidators(&res.upd)
		}
		return res

	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		fail(httpError(resp))
		forgetRedirect(&res.upd, fd)
		return res

	case resp.StatusCode < 200 || resp.StatusCode > 299:
		res.blocked = blockedByCloudflare(resp)
		return fail(httpError(resp))
	}

	body := &trackedReader{r: resp.Body}
	parsed, err := parseDocument(io.LimitReader(body, maxBodyBytes), fd.Fields)
	if err != nil {
		if body.err != nil { // the transfer failed, not the document
			return fail(downloadError(body.err))
		}
		return fail(parseError(err, body.n, resp.Header.Get("Content-Type")))
	}

	strip, err := compileStrip(fd.StripSelectors)
	if err != nil {
		return fail(firehose.Errorf(firehose.EINVALID, "strip_selectors: %v", err))
	}

	base := redirect.finalURL // where the document came from, after redirects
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
	p.RSSTranslator = &rssTranslator{gofeed.DefaultRSSTranslator{DisableContentImageScan: true}}
	p.AtomTranslator = &atomTranslator{}
	return p
}

// parseFeed reads a document of any kind. gofeed recognizes JSON only when all of
// it fits its 4 KB peek, so JSON doesn't go through its detection.
func parseFeed(r io.Reader) (*gofeed.Feed, error) {
	br := bufio.NewReader(r)
	head, _ := br.Peek(512) // an error comes back on the next read
	if !bytes.HasPrefix(bytes.TrimLeft(head, "\ufeff \t\r\n"), []byte("{")) {
		return newParser().Parse(br)
	}
	doc, err := io.ReadAll(br)
	if err != nil {
		return nil, err
	}
	src, err := new(json.Parser).Parse(bytes.NewReader(bytes.TrimLeft(doc, "\ufeff")))
	if err != nil {
		return nil, err
	}
	if src.Version == "" && src.Items == nil { // some other JSON
		return nil, gofeed.ErrFeedTypeNotDetected
	}
	return new(jsonTranslator).Translate(src)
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
// basis for replacing anything, so the full fetch stays due; with current_only, it
// says that nothing is going on.
func (f *Fetcher) accept(res *result, parsed *gofeed.Feed, base string, now time.Time, strip []cascadia.SelectorGroup) {
	fd := res.feed
	// base ends up in published links, so it must not carry credentials.
	items, skipped := f.convert(fd, firehose.PublicURL(base), parsed, now, strip)
	res.items = items
	res.upd = success(now, len(items) > 0 || fd.CurrentOnly)
	asked := askedInterval(parsed)
	res.upd.AskedInterval = &asked
	if len(items) == 0 && (len(parsed.Items) > 0 || !fd.CurrentOnly) {
		note := nothingKept(len(parsed.Items), skipped)
		res.upd.LastError = &note
	}
	key := f.settingsKey(fd)
	changed := key != fd.SettingsKey
	persistSelfTitle(&res.upd, fd, parsed, changed)
	if fd.CurrentOnly {
		res.upd.SettingsKey = &key
		res.replace = true
		return
	}
	if changed && len(parsed.Items) > 0 {
		res.upd.SettingsKey = &key
		if res.replace = replacesItems(fd.SettingsKey, key); res.replace {
			res.listed = listedIdentities(parsed, fd.RewriteHost)
		}
	}
}

// retryConfiguredAfter is how many failures in a row at a redirect's target it
// takes before every other attempt goes to the configured URL.
const retryConfiguredAfter = 3

// tryConfigured reports whether this attempt goes to the configured URL instead of
// the remembered target.
func tryConfigured(fd *firehose.Feed) bool {
	return fd.CanonicalURL != "" && fd.FailCount >= retryConfiguredAfter && fd.FailCount%2 == 1
}

// fetchURL is the address to fetch.
func fetchURL(fd *firehose.Feed) string {
	if fd.CanonicalURL != "" && !tryConfigured(fd) {
		return fd.CanonicalURL
	}
	return fd.URL
}

// lockHost makes fetches from one host take turns, if per_host_serial is on. Call
// what it returns to let the next one go.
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

// sharedHeaders are the configured headers that may go to another site. Any other,
// such as X-Api-Key, may hold a secret.
var sharedHeaders = map[string]bool{
	"Accept": true, "Accept-Language": true, "Referer": true, "User-Agent": true,
}

// sameSite reports whether to is on configured's host or a subdomain of it, and as
// secure.
func sameSite(configured string, to *url.URL) bool {
	from, err := url.Parse(configured)
	if err != nil {
		return false
	}
	if insecure(from, to) {
		return false
	}
	a, b := strings.ToLower(from.Hostname()), strings.ToLower(to.Hostname())
	return a == b || strings.HasSuffix(b, "."+a)
}

// insecure reports whether going from one address to another gives up HTTPS.
func insecure(from, to *url.URL) bool {
	return from.Scheme == "https" && to.Scheme != "https"
}

// buildFeedRequest builds the request that fetches and `firehose test` share.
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
	// A remembered redirect may lead to another site. Headers meant for the
	// configured one stay behind, as they do when the redirect is followed.
	trusted := sameSite(fd.URL, req.URL)
	for k, v := range fd.Headers {
		if !trusted && !sharedHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

// buildRequest makes the request conditional, unless the stored items came from
// other settings and a 304 would be no use.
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

// redirectHop is one redirect.
type redirectHop struct {
	Status int
	To     string
}

// redirectTrace records the redirects followed. Only when every one was permanent
// is the final address worth remembering.
type redirectTrace struct {
	allPermanent bool
	finalURL     string
	hops         []redirectHop
}

// doFollow sends fd's request and records its redirects in trace.
func doFollow(base *http.Client, req *http.Request, fd *firehose.Feed) (*http.Response, redirectTrace, error) {
	trace := redirectTrace{allPermanent: true}
	client := *base
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return firehose.Errorf(firehose.EHTTP, "gave up after 10 redirects")
		}
		if !sameSite(fd.URL, req.URL) { // net/http knows only the usual login headers
			for k := range fd.Headers {
				if !sharedHeaders[http.CanonicalHeaderKey(k)] {
					req.Header.Del(k)
				}
			}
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

// drainClose reads a little of what is left, so the connection can be reused, and
// closes the body.
func drainClose(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
}

// persistValidators stores the ETag and Last-Modified of a response, or clears them
// if it has none.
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

// success is the update after a fetch that worked. LastSuccess changes only if it
// brought items.
func success(now time.Time, producedItems bool) firehose.FeedUpdate {
	zero := 0
	empty := ""
	var noBackoff time.Time // zero: due at the next run
	upd := firehose.FeedUpdate{
		FailCount:    &zero,
		LastStatus:   &empty,
		LastError:    &empty,
		LastFetched:  &now,
		NextEarliest: &noBackoff,
	}
	if producedItems {
		upd.LastSuccess = &now
	}
	return upd
}

// unchanged is success for a 304. What the last document brought still holds.
func unchanged(fd *firehose.Feed, now time.Time) firehose.FeedUpdate {
	upd := success(now, false)
	if fd.LastStatus == "" {
		upd.LastError = nil
	}
	return upd
}

// maxReason bounds the reason kept for the health page, in characters.
const maxReason = 200

// failure is the update after a fetch that failed, with a longer wait each time.
func (f *Fetcher) failure(fd *firehose.Feed, err error) firehose.FeedUpdate {
	code, reason := describe(err)
	if r := []rune(reason); len(r) > maxReason {
		reason = string(r[:maxReason]) + "\u2026"
	}
	now := f.Now()
	fails := fd.FailCount + 1
	next := now.Add(backoff(fails))
	return firehose.FeedUpdate{
		FailCount:    &fails,
		LastStatus:   &code,
		LastError:    &reason,
		LastFetched:  &now,
		NextEarliest: &next,
	}
}

// persistRedirect remembers where the redirects led, if all were permanent.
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

// forgetValidators makes the next fetch a full one.
func forgetValidators(upd *firehose.FeedUpdate) {
	none := ""
	upd.ETag, upd.LastModified = &none, &none
}

// forgetRedirect drops a remembered target that has gone, and the validators that
// came from it. The next attempt goes to the configured URL.
func forgetRedirect(upd *firehose.FeedUpdate, fd *firehose.Feed) {
	if fd.CanonicalURL == "" || tryConfigured(fd) {
		return // a failing configured URL says nothing about the target
	}
	none := ""
	upd.CanonicalURL = &none
	forgetValidators(upd)
}

// backoff is the wait after n failures in a row.
func backoff(fails int) time.Duration {
	if fails < 1 {
		fails = 1
	}
	shift := min(fails-1, 5)
	d := min(time.Hour<<uint(shift), maxBackoff)
	return d
}

// hideCredentials strips the user name and password from the address the HTTP
// client quotes in err.
func hideCredentials(err error) {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = firehose.PublicURL(ue.URL)
	}
}
