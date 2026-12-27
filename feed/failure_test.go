package feed

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mwyvr/firehose"
)

// A fetch and firehose test must name the same failure, in words that are safe
// on a public page.
func TestFailureReasons(t *testing.T) {
	mux := http.NewServeMux()
	reply := func(path string, status int, contentType, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
	}
	reply("/403", 403, "text/html", "no")
	reply("/401", 401, "text/html", "no")
	reply("/429", 429, "text/html", "no")
	reply("/503", 503, "text/html", "no")
	reply("/522", 522, "text/html", "no")
	reply("/404", 404, "text/html", "no")
	reply("/page", 200, "text/html; charset=utf-8", "<!DOCTYPE html><html><body>hi</body></html>")
	reply("/empty", 200, "text/xml", "")
	reply("/broken", 200, "text/xml", "<rss version=\"2.0\"><channel><item>")
	mux.HandleFunc("/bot", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(403)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	mux.HandleFunc("/stall", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<rss>"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/cut", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("<rss>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	secure := httptest.NewTLSServer(mux)
	defer secure.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://user:s3cret@" + ln.Addr().String() + "/"
	_ = ln.Close()

	for _, x := range []struct{ url, code, reason string }{
		{srv.URL + "/403", firehose.EHTTP, "HTTP 403 Forbidden: blocked"},
		{srv.URL + "/401", firehose.EHTTP, "HTTP 401 Unauthorized: needs a login"},
		{srv.URL + "/429", firehose.EHTTP, "HTTP 429 Too Many Requests"},
		{srv.URL + "/503", firehose.EHTTP, "HTTP 503 Service Unavailable: trouble"},
		{srv.URL + "/522", firehose.EHTTP, "HTTP 522: trouble"},
		{srv.URL + "/404", firehose.ENOTFOUND, "HTTP 404 Not Found"},
		{srv.URL + "/bot", firehose.EHTTP, "Cloudflare"},
		{srv.URL + "/loop", firehose.EHTTP, "gave up after 10 redirects"},
		{srv.URL + "/page", firehose.EPARSE, "not a feed, the site sent text/html"},
		{srv.URL + "/empty", firehose.EPARSE, "empty response"},
		{srv.URL + "/broken", firehose.EPARSE, "broken feed"},
		{srv.URL + "/slow", firehose.ETIMEOUT, "no answer in time"},
		{srv.URL + "/stall", firehose.ETIMEOUT, "download cut short: stalled"},
		{srv.URL + "/cut", firehose.ENETWORK, "download cut short: connection closed early"},
		{secure.URL + "/404", firehose.ENETWORK, "certificate is not trusted"},
		{strings.Replace(srv.URL, "http:", "https:", 1) + "/404", firehose.ENETWORK, "does not answer in HTTPS"},
		{refused, firehose.ENETWORK, "connection refused"},
		{"file:///no/such/feed.xml", firehose.ENOTFOUND, "no such file"},
	} {
		h := newHarness(t, []*firehose.Feed{{ID: 1, URL: x.url}})
		h.fetcher.cfg.Fetch.Timeout = firehose.Duration(300 * time.Millisecond)
		h.fetcher.client = newHTTPClient(h.fetcher.cfg.Fetch)
		if err := h.fetcher.Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		upd := h.lastUpdate(t)
		if *upd.LastStatus != x.code || !strings.Contains(*upd.LastError, x.reason) {
			t.Errorf("fetch %s: %s, %q", x.url, *upd.LastStatus, *upd.LastError)
		}
		if strings.Contains(*upd.LastError, "127.0.0.1") {
			t.Errorf("fetch %s: address in %q", x.url, *upd.LastError)
		}
		_, err := RunProbe(context.Background(), h.fetcher.cfg.Fetch, ProbeRequest{URL: x.url})
		if firehose.ErrorCode(err) != x.code || !strings.Contains(err.Error(), x.reason) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("test %s: %v", x.url, err)
		}
	}
}

func TestSuccessClearsReason(t *testing.T) {
	if upd := success(time.Now(), true); upd.LastError == nil || *upd.LastError != "" {
		t.Error("reason kept")
	}
}

func TestProbeShowsRedirectsOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.RedirectHandler("/again", http.StatusMovedPermanently))
	defer srv.Close()
	p, err := RunProbe(context.Background(), testConfig().Fetch, ProbeRequest{URL: srv.URL})
	if err == nil || len(p.Hops) == 0 || p.ChainPermanent {
		t.Errorf("%d hops, permanent %v, %v", len(p.Hops), p.ChainPermanent, err)
	}
}
