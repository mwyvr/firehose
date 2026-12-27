package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

func TestSchedule(t *testing.T) {
	var status int
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(rssBody("https://x.example")))
	}))
	defer srv.Close()
	retry := func(v string) http.Header { return http.Header{"Retry-After": {v}} }

	for _, x := range []struct {
		name     string
		status   int
		header   http.Header
		every    time.Duration
		min, max time.Duration // until the next fetch
	}{
		{"every run", 200, nil, 0, 0, 0},
		{"fetch_every", 200, nil, 6 * time.Hour, 5*time.Hour + 44*time.Minute, 6 * time.Hour},
		{"unchanged", 304, nil, 6 * time.Hour, 5*time.Hour + 44*time.Minute, 6 * time.Hour},
		{"backoff", 500, nil, 0, 59 * time.Minute, time.Hour},
		{"fetch_every outlasts backoff", 500, nil, 6 * time.Hour, 5*time.Hour + 44*time.Minute, 6 * time.Hour},
		{"told to wait", 429, retry("10800"), 0, 179 * time.Minute, 3 * time.Hour},
		{"told a time", 503, retry(time.Now().Add(5 * time.Hour).UTC().Format(http.TimeFormat)), 0, 299 * time.Minute, 5 * time.Hour},
		{"short wait keeps backoff", 429, retry("5"), 0, 59 * time.Minute, time.Hour},
		{"absurd wait is capped", 429, retry("999999999"), 0, maxWait - time.Minute, maxWait},
		{"dead site after many failures", 500, nil, 0, 24*time.Hour - time.Minute, 24 * time.Hour},
		{"Cloudflare after many failures", 403, http.Header{"Server": {"cloudflare"}}, 0, 119 * time.Minute, 2 * time.Hour},
		{"Cloudflare with fetch_every after many failures", 403, http.Header{"Cf-Mitigated": {"challenge"}}, 4 * time.Hour, 3*time.Hour + 44*time.Minute, 4 * time.Hour},
		{"nonsense is ignored", 429, retry("soon"), 0, 59 * time.Minute, time.Hour},
	} {
		status, header = x.status, x.header
		fd := &firehose.Feed{ID: 1, URL: srv.URL}
		if strings.HasSuffix(x.name, "after many failures") {
			fd.FailCount = 9
		}
		h := newHarness(t, []*firehose.Feed{fd})
		h.fetcher.cfg.Feeds = []firehose.FeedConf{{URL: srv.URL, FetchEvery: firehose.Duration(x.every)}}
		if err := h.fetcher.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		next := h.lastUpdate(t).NextEarliest
		switch {
		case x.max == 0:
			if !next.IsZero() {
				t.Errorf("%s: next fetch %v", x.name, next)
			}
		case time.Until(*next) < x.min-time.Second || time.Until(*next) > x.max:
			t.Errorf("%s: next fetch in %v", x.name, time.Until(*next))
		}
	}
}

func TestAskedInterval(t *testing.T) {
	const sy = ` xmlns:sy="http://purl.org/rss/1.0/modules/syndication/"`
	for _, x := range []struct {
		channel string
		want    time.Duration
		asks    string
	}{
		{"", 0, ""},
		{"<ttl>360</ttl>", 6 * time.Hour, "6 hours"},
		{"<ttl>60</ttl>", time.Hour, ""},
		{"<ttl>junk</ttl>", 0, ""},
		{"<sy:updatePeriod>daily</sy:updatePeriod>", 24 * time.Hour, "1 day"},
		{"<sy:updatePeriod> hourly </sy:updatePeriod><sy:updateFrequency>1</sy:updateFrequency>", time.Hour, ""},
		{"<sy:updatePeriod>daily</sy:updatePeriod><sy:updateFrequency>4</sy:updateFrequency>", 6 * time.Hour, "6 hours"},
	} {
		parsed, err := newParser().ParseString(`<rss version="2.0"` + sy + `><channel><title>t</title>` + x.channel + `</channel></rss>`)
		if err != nil {
			t.Fatal(err)
		}
		if got := askedInterval(parsed); got != x.want || Asks(got, 0) != x.asks {
			t.Errorf("%s: %v, %q", x.channel, got, Asks(got, 0))
		}
	}
	if Asks(6*time.Hour, 6*time.Hour) != "" {
		t.Error("hint shown although fetch_every obeys")
	}
}

func TestRefusalWording(t *testing.T) {
	for _, x := range []struct {
		status int
		header http.Header
		want   string
	}{
		{403, http.Header{"Server": {"cloudflare"}}, "behind Cloudflare"},
		{403, http.Header{}, "another user_agent"},
		{429, http.Header{"Retry-After": {"7200"}}, "a longer fetch_every may help; asked to wait 2 hours"},
	} {
		if got := httpError(&http.Response{StatusCode: x.status, Header: x.header}); !strings.Contains(got.Message, x.want) {
			t.Errorf("%d: %s", x.status, got.Message)
		}
	}
}

func TestWorkersBoundedByFeeds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n := runtime.NumGoroutine(); n > 1000 {
			t.Errorf("%d goroutines for one feed", n)
		}
		_, _ = w.Write([]byte(rssBody("https://x.example")))
	}))
	defer srv.Close()
	h := newHarness(t, []*firehose.Feed{{ID: 1, URL: srv.URL}})
	h.fetcher.cfg.Fetch.Concurrency = 50000
	if err := h.fetcher.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}
