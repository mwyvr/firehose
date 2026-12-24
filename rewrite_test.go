package firehose

import "testing"

func TestRewriteHost(t *testing.T) {
	rules := map[string]string{"wrong.example": "right.example"}
	cases := []struct{ name, in, want string }{
		{"exact host", "https://wrong.example/news/a/", "https://right.example/news/a/"},
		{"subdomain via apex key", "https://www.wrong.example/news/a/", "https://right.example/news/a/"},
		{"case-insensitive", "https://WWW.Wrong.Example/a", "https://right.example/a"},
		{"path and query preserved", "https://wrong.example/a?p=1&q=2", "https://right.example/a?p=1&q=2"},
		{"scheme preserved", "http://wrong.example/a", "http://right.example/a"},
		{"unrelated host untouched", "https://other.example/a", "https://other.example/a"},
		{"suffix-similar host untouched", "https://notwrong.example/a", "https://notwrong.example/a"},
		{"opaque guid untouched", "urn:uuid:1234-abcd", "urn:uuid:1234-abcd"},
		{"empty untouched", "", ""},
	}
	for _, tc := range cases {
		if got := RewriteHost(tc.in, rules); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
	if got := RewriteHost("https://wrong.example/a", nil); got != "https://wrong.example/a" {
		t.Errorf("nil rules must be identity: %q", got)
	}
}

// Overlapping keys must not depend on map iteration order.
func TestRewriteHostMostSpecificWins(t *testing.T) {
	rules := map[string]string{"wrong.example": "apex.example", "sub.wrong.example": "sub.example"}
	for range 100 {
		if got := RewriteHost("https://a.sub.wrong.example:8443/x", rules); got != "https://sub.example:8443/x" {
			t.Fatalf("specific key: got %q", got)
		}
		if got := RewriteHost("https://www.wrong.example/x", rules); got != "https://apex.example/x" {
			t.Fatalf("apex key: got %q", got)
		}
	}
}

func TestPublicURLMistyped(t *testing.T) {
	for raw, want := range map[string]string{
		"user:pass@x.example/feed":           "x.example/feed",
		"user@x.example:pass@x.example/feed": "x.example/feed",
		"https:user:pass@x.example/feed":     "https:x.example/feed",
		"https:/user:pass@x.example/feed":    "https:/x.example/feed",
		"https//user:pass@x.example/feed":    "https//x.example/feed",
		"htps:/user:pass@x.example/feed":     "htps:/x.example/feed",
		"https://user:pa ss@x.example/feed":  "https://x.example/feed",
		"https://user:pa/ss@x.example/feed":  "https://x.example/feed",
		"https://user:pa#ss@x.example/feed":  "https://x.example/feed",
		"https://user:pass@x.example/a@b":    "https://x.example/a@b",
		"https://x.example/@someone/feed":    "https://x.example/@someone/feed",
		"x.example/@someone/feed":            "x.example/@someone/feed",
		"file:///home/me@work/feed.xml":      "file:///home/me@work/feed.xml",
	} {
		if got := PublicURL(raw); got != want {
			t.Errorf("PublicURL(%q) = %q, want %q", raw, got, want)
		}
	}
}
