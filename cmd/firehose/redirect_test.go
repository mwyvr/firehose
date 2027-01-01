package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A feed moves for good, and its new address was last modified before the old one.
func TestMovedFeedIsFetchedInFull(t *testing.T) {
	now := time.Now().UTC()
	moved := false
	full := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		title, modified := "Old site story", now
		if r.URL.Path == "/new" {
			title, modified = "New site story", now.Add(-72*time.Hour)
			if r.Header.Get("If-Modified-Since") == "" {
				full++
			}
		} else if moved {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
			return
		}
		body := fmt.Sprintf(`<rss version="2.0"><channel><title>T</title>%s</channel></rss>`, entry(title, "https://e.example"+r.URL.Path))
		http.ServeContent(w, r, "feed.xml", modified, strings.NewReader(body))
	}))
	defer s.Close()
	d := t.TempDir()
	generate(t, d, s.URL+"/old")
	moved = true
	for range 4 {
		generate(t, d, s.URL+"/old")
	}
	wantShown(t, "moved", page(t, d, "index.html"), []string{"New site story"}, nil)
	if full != 1 {
		t.Errorf("%d full fetches of the new address", full)
	}
}

func TestRedirectsTakeTurns(t *testing.T) {
	var active, overlaps atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if active.Add(1) > 1 {
			overlaps.Add(1)
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		_, _ = fmt.Fprintf(w, `<rss version="2.0"><channel><title>T</title>%s</channel></rss>`, entry("Story", "https://e.example/1"))
	}))
	defer dest.Close()
	urls := []string{dest.URL + "/a"}
	for range 3 {
		src := httptest.NewServer(http.RedirectHandler(dest.URL+"/b", http.StatusFound))
		defer src.Close()
		urls = append(urls, src.URL)
	}
	generate(t, t.TempDir(), urls...)
	if n := overlaps.Load(); n > 0 {
		t.Errorf("%d requests to one host overlapped", n)
	}
}
