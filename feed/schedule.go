package feed

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mmcdole/gofeed/rss"
	"github.com/mwyvr/firehose"
)

// maxWait bounds how long a Retry-After is honoured.
const maxWait = 7 * 24 * time.Hour

// blockedWait bounds the backoff after a Cloudflare block. Those come and go,
// unlike a dead site.
const blockedWait = 2 * time.Hour

// schedule sets when res's feed is next due: after its fetch_every, any backoff,
// and any wait the site asked for, whichever is longest.
func (f *Fetcher) schedule(res *result) {
	now := f.Now()
	wait := res.wait
	if every := res.feed.FetchEvery; every > 0 {
		// Runs start at slightly different times; without some slack a feed
		// due every 6 hours would often wait for a seventh.
		wait = max(wait, every-min(every/10, 15*time.Minute))
	}
	if limit := now.Add(blockedWait); res.blocked && res.upd.NextEarliest.After(limit) {
		res.upd.NextEarliest = &limit
	}
	next := now.Add(wait)
	if wait > 0 && (res.upd.NextEarliest == nil || next.After(*res.upd.NextEarliest)) {
		res.upd.NextEarliest = &next
	}
}

// retryAfter is the wait a refusing or overloaded server asks for, or 0.
func retryAfter(resp *http.Response, now time.Time) time.Duration {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0
	}
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	var wait time.Duration
	if secs, err := strconv.ParseInt(v, 10, 32); err == nil {
		wait = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(v); err == nil {
		wait = at.Sub(now)
	}
	return min(max(wait, 0), maxWait)
}

// rssTranslator adds what gofeed's own leaves out: the channel's ttl, and the link
// of an item that has it only as a permanent GUID.
type rssTranslator struct{ gofeed.DefaultRSSTranslator }

const ttlKey = "ttl"

func (t *rssTranslator) Translate(feed any) (*gofeed.Feed, error) {
	out, err := t.DefaultRSSTranslator.Translate(feed)
	src, ok := feed.(*rss.Feed)
	if err != nil || !ok {
		return out, err
	}
	if src.TTL != "" {
		if out.Custom == nil {
			out.Custom = map[string]string{}
		}
		out.Custom[ttlKey] = src.TTL
	}
	if len(src.Items) != len(out.Items) {
		return out, nil
	}
	for i, item := range src.Items {
		if g := item.GUID; strings.TrimSpace(out.Items[i].Link) == "" && g != nil && g.IsPermalink == "true" && isWebAddress(g.Value) {
			out.Items[i].Link = strings.TrimSpace(g.Value)
		}
	}
	return out, nil
}

func isWebAddress(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}

var updatePeriods = map[string]time.Duration{
	"hourly": time.Hour, "daily": 24 * time.Hour, "weekly": 7 * 24 * time.Hour,
}

// askedInterval is the time between fetches the feed asks for, from RSS ttl
// (minutes) or the syndication module, or 0 if it does not say.
func askedInterval(parsed *gofeed.Feed) time.Duration {
	if mins, err := strconv.ParseInt(strings.TrimSpace(parsed.Custom[ttlKey]), 10, 32); err == nil && mins > 0 {
		return time.Duration(min(mins, int64(maxWait/time.Minute))) * time.Minute
	}
	sy := func(name string) string {
		if e := parsed.Extensions["sy"][name]; len(e) > 0 {
			return strings.ToLower(strings.TrimSpace(e[0].Value))
		}
		return ""
	}
	period := updatePeriods[sy("updatePeriod")]
	if n, err := strconv.ParseInt(sy("updateFrequency"), 10, 32); err == nil && n > 1 {
		period /= time.Duration(n)
	}
	return period
}

// usualInterval is the gap between runs of an hourly timer. A feed that
// asks for no more than that is getting it.
const usualInterval = time.Hour

// Asks words the interval a feed asks for, or "" if every already allows it.
func Asks(asked, every time.Duration) string {
	if asked <= max(every, usualInterval) {
		return ""
	}
	return firehose.Span(asked)
}
