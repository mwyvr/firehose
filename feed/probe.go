package feed

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mwyvr/firehose"
)

// Probe is what `firehose test` learned about a feed. It doesn't touch the cache.
type Probe struct {
	FinalURL       string
	Hops           []ProbeHop
	ChainPermanent bool   // every one permanent, so a fetch would remember FinalURL
	Timezone       string // for dates without a zone

	Status       int
	Proto        string // HTTP/1.1, by design
	ContentType  string
	ETag         string
	LastModified string
	Server       string
	BodyBytes    int
	BodySnippet  string // start of a body that didn't parse; often a block page

	FeedType    string
	FeedVersion string
	FeedTitle   string
	ItemCount   int
	Asks        string // time between fetches the feed asks for, if over an hour
	// How the entries' dates were found. Undated ones get the time of their first
	// fetch.
	DatesFeed     int
	DatesRescued  int
	DatesUnparsed int // or too far ahead
	First         *ProbeItem
}

// ProbeHop is one redirect.
type ProbeHop struct {
	Status int
	To     string
}

// ProbeItem describes the first entry, processed as a fetch would.
type ProbeItem struct {
	Title         string
	Link          string
	GUID          string
	Published     time.Time
	PublishedTier string // DateFromFeed | DateRescued | DateNone
	PublishedRaw  string // as the feed wrote it
	FullContent   bool   // the feed sent the whole story
	Words         int
	LeadImage     string
}

// snippetLen is how much of an unreadable body to show, in bytes.
const snippetLen = 300

// ProbeRequest is a URL to test and the overrides a feed could set, to find out what
// a site accepts.
type ProbeRequest struct {
	URL       string
	UserAgent string // "" sends the usual one
	Headers   map[string]string
	Timezone  string // for dates without a zone; UTC if nil
	Fields    *firehose.Fields
}

// RunProbe fetches one feed as a run would, but without the cache. It always
// returns a Probe, with whatever it learned before any error.
func RunProbe(ctx context.Context, fetch firehose.FetchConfig, preq ProbeRequest) (*Probe, error) {
	feedURL := preq.URL
	p := &Probe{FinalURL: feedURL}
	if preq.Timezone != "" {
		if _, err := time.LoadLocation(preq.Timezone); err != nil {
			return p, firehose.Errorf(firehose.EINVALID, "bad timezone %q: %v", preq.Timezone, err)
		}
	}
	p.Timezone = feedLocation(preq.Timezone).String()

	if firehose.IsLocalFeed(feedURL) {
		return probeLocal(p, feedURL, preq)
	}

	fd := &firehose.Feed{URL: feedURL, UserAgent: preq.UserAgent, Headers: preq.Headers}
	req, err := buildFeedRequest(ctx, fetch, fd)
	if err != nil {
		// The cause can quote part of a password.
		return p, firehose.Errorf(firehose.EINVALID, "bad url %q", firehose.PublicURL(feedURL))
	}

	resp, trace, err := doFollow(newHTTPClient(fetch), req, fd)
	for _, h := range trace.hops {
		h.To = firehose.PublicURL(h.To)
		p.Hops = append(p.Hops, ProbeHop(h))
	}
	if trace.finalURL != "" {
		p.FinalURL = trace.finalURL
	}
	p.FinalURL = firehose.PublicURL(p.FinalURL) // as in a fetch, relative links resolve against this
	p.ChainPermanent = err == nil && trace.allPermanent && len(trace.hops) > 0
	if err != nil {
		hideCredentials(err)
		code, reason := describe(err)
		return p, firehose.Errorf(code, "%s (%v)", reason, err)
	}
	defer func() { _ = resp.Body.Close() }()

	p.Status = resp.StatusCode
	p.Proto = resp.Proto
	p.ContentType = resp.Header.Get("Content-Type")
	p.ETag = resp.Header.Get("ETag")
	p.LastModified = resp.Header.Get("Last-Modified")
	p.Server = resp.Header.Get("Server")

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return p, downloadError(err)
	}
	p.BodyBytes = len(body)

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		p.BodySnippet = snippet(body)
		return p, httpError(resp)
	}

	return analyzeProbeBody(p, body, p.FinalURL, preq)
}

func snippet(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > snippetLen {
		cut := snippetLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut-- // don't end inside a character
		}
		s = s[:cut] + "\u2026"
	}
	return s
}

// analyzeProbeBody fills in what the document itself tells.
func analyzeProbeBody(p *Probe, body []byte, feedURL string, preq ProbeRequest) (*Probe, error) {
	loc := feedLocation(preq.Timezone)
	parsed, err := parseDocument(bytes.NewReader(body), preq.Fields)
	if err != nil {
		p.BodySnippet = snippet(body)
		return p, parseError(err, int64(len(body)), p.ContentType)
	}

	p.FeedType = parsed.FeedType
	p.FeedVersion = parsed.FeedVersion
	p.FeedTitle = plainTitle(parsed.Title)
	p.ItemCount = len(parsed.Items)
	p.Asks = Asks(askedInterval(parsed), 0)

	now := time.Now()
	for _, it := range parsed.Items {
		if it == nil {
			continue
		}
		switch _, tier := usableDate(it, now, loc); tier {
		case DateFromFeed:
			p.DatesFeed++
		case DateRescued:
			p.DatesRescued++
		default:
			p.DatesUnparsed++
		}
	}

	if len(parsed.Items) > 0 && parsed.Items[0] != nil {
		it := parsed.Items[0]
		raw, summaryRaw, full := selectBody(it)
		link, base := itemLink(it.Link, feedURL, nil)
		clean, words := sanitize(raw, base, nil)
		summary, _ := sanitize(summaryRaw, base, nil)
		lead := leadImage(it, clean, summary, base)
		published, tier := usableDate(it, now, loc)
		p.First = &ProbeItem{
			Title:         plainTitle(it.Title),
			Link:          link,
			GUID:          it.GUID,
			Published:     published,
			PublishedTier: tier,
			PublishedRaw:  rawDate(it),
			FullContent:   full,
			Words:         words,
			LeadImage:     lead,
		}
	}
	return p, nil
}

// probeLocal tests a local feed.
func probeLocal(p *Probe, feedURL string, preq ProbeRequest) (*Probe, error) {
	path := firehose.LocalFeedPath(feedURL)
	fi, err := statLocal(path)
	if err != nil {
		if firehose.ErrorCode(err) == firehose.EINVALID {
			return p, err
		}
		code, reason := describe(err)
		return p, firehose.Errorf(code, "%s (%v)", reason, err)
	}
	p.LastModified = fi.ModTime().UTC().Format(http.TimeFormat)

	fh, err := os.Open(path)
	if err != nil {
		code, reason := describe(err)
		return p, firehose.Errorf(code, "%s (%v)", reason, err)
	}
	defer func() { _ = fh.Close() }()
	body, err := io.ReadAll(io.LimitReader(fh, maxBodyBytes))
	if err != nil {
		return p, firehose.Errorf(firehose.EINTERNAL, "read: %v", err)
	}
	p.BodyBytes = len(body)
	return analyzeProbeBody(p, body, feedURL, preq)
}
