package feed

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/mwyvr/firehose"
)

func TestLocalPipeFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.xml")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 2)
	go func() {
		done <- NewFetcher(testConfig(), nil, nil).fetchLocal(&firehose.Feed{URL: "file://" + path}).err
		_, err := RunProbe(context.Background(), firehose.FetchConfig{}, ProbeRequest{URL: "file://" + path})
		done <- err
	}()
	for range 2 {
		select {
		case err := <-done:
			if err == nil {
				t.Error("a pipe was read")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("hangs on a pipe")
		}
	}
}

func TestOddJSONFeed(t *testing.T) {
	parsed, err := parseFeed(strings.NewReader(`{"version":"https://jsonfeed.org/version/1.1","title":"T","items":[null,
		{"id":" ","url":"https://x.example/a","title":"A","author":{"name":"  "}},
		{"id":" ","url":"https://x.example/b","title":"B"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	items, _ := NewFetcher(testConfig(), nil, nil).convert(&firehose.Feed{}, "https://x.example/", parsed, time.Now(), nil)
	if len(items) != 2 || items[0].GUID != "https://x.example/a" || items[0].Author != "" {
		t.Errorf("%d items, first %+v", len(items), items[0])
	}
}

func TestFragmentIsNoLeadImage(t *testing.T) {
	entry := &gofeed.Item{Enclosures: []*gofeed.Enclosure{{URL: "#", Type: "image/png"}, {URL: "/b.png", Type: "image/png"}}}
	if got := leadImage(entry, "", "", "https://x.example/a"); got != "https://x.example/b.png" {
		t.Error(got)
	}
}

func TestQuotesAroundImages(t *testing.T) {
	const img = `<img src="https://x.example/a.png"/>`
	for in, want := range map[string]string{
		`<p>"a ` + img + `" b</p>`:           `<p>“a ` + img + `” b</p>`,
		`<p>"a` + img + `" b</p>`:            `<p>“a` + img + `” b</p>`,
		`<p>A photo.` + img + `"Hi" she</p>`: `<p>A photo.` + img + `“Hi” she</p>`,
		`<p>` + img + `"Hi"</p>`:             `<p>` + img + `“Hi”</p>`,
	} {
		if got := normalizeTypography(in); strings.ReplaceAll(got, "/>", ">") != strings.ReplaceAll(want, "/>", ">") {
			t.Errorf("%s\n got %s", in, got)
		}
	}
}

func TestHugeTTL(t *testing.T) {
	if got := askedInterval(&gofeed.Feed{Custom: map[string]string{ttlKey: "2147483647"}}); got != maxWait {
		t.Error(got)
	}
}
