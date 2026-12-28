package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// captureStdout returns what f prints, and its error if it has one.
func captureStdout(t *testing.T, f func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	err = f()
	os.Stdout = stdout
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if err != nil {
		return string(out) + err.Error()
	}
	return string(out)
}

// probe returns everything `firehose test` shows for a URL.
func probe(t *testing.T, url string) string {
	t.Helper()
	return captureStdout(t, func() error {
		return runTest(context.Background(), t.TempDir()+"/none.toml", []string{url})
	})
}

func TestProbeHidesCredentials(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/feed", http.StatusMovedPermanently)
			return
		}
		_, auth, _ = r.BasicAuth()
		_, _ = io.WriteString(w, `<rss version="2.0"><channel><title>T</title><item><title>A</title><link>/one</link>`+
			`<description>&lt;img src="/p.png"&gt; text</description></item></channel></rss>`)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	out := probe(t, "http://me:s3cret@"+host+"/old")
	if auth != "s3cret" {
		t.Errorf("server got password %q", auth)
	}
	for _, want := range []string{"GET " + srv.URL + "/old", "301 " + srv.URL + "/feed", srv.URL + "/one", srv.URL + "/p.png"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, u := range []string{"http://127.0.0.1:1/f", "http://" + host + ":x/f"} {
		out += probe(t, strings.Replace(u, "http://", "http://me:s3cret@", 1))
		out += probe(t, strings.Replace(u, "http://", "http://s3cret@", 1))
	}
	out += probe(t, "http://me:s3cret/x@"+host+"/f")
	if strings.Contains(out, "s3cret") || strings.Contains(out, "me:") {
		t.Errorf("credentials shown:\n%s", out)
	}
}
