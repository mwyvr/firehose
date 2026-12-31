package firehose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRejects(t *testing.T) {
	allOutput := `
[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`
	cases := []struct {
		name    string
		toml    string
		wantMsg string
	}{
		{"retention shorter than window", `
display_window = "720h"
cache_retention = "336h"
` + allOutput, "cache_retention"},

		{"zero display window", "display_window = \"0s\"\n" + allOutput, "display_window"},
		{"negative windows", "display_window = \"-1h\"\ncache_retention = \"-1h\"\n" + allOutput, "display_window"},
		{"negative feed window", allOutput + "[[feed]]\nurl = \"https://a.example/f\"\ndisplay_window = \"-1h\"\n", "display_window"},
		{"no fetch timeout", "[fetch]\ntimeout = \"0s\"\n" + allOutput, "timeout"},
		{"duplicate output file, spelled differently", "[[output]]\nname = \"a\"\nfile = \"x.html\"\n[[output]]\nname = \"b\"\nfile = \"./x.html\"\n", "both write"},
		{"output overwrites health page", "[[output]]\nname = \"x\"\nfile = \"./firehose.html\"\n", "firehose.html"},
		{"feed url scheme", allOutput + "[[feed]]\nurl = \"ftp://a.example/f\"\n", "http"},
		{"feed url garbage", allOutput + "[[feed]]\nurl = \"not a url\"\n", "http"},
		{"feed without categories (no ALL river)", "[[output]]\nname = \"x\"\nfile = \"x.html\"\ncategories = [\"x\"]\n" +
			"[[feed]]\nurl = \"https://a.example/f\"\n", "no categories"},

		{"unreachable feed category (no ALL river)", `
[[output]]
name = "gov"
file = "gov.html"
categories = ["gov"]

[[feed]]
url = "https://a.example/feed"
categories = ["photography"]
`, "photography"},

		{"duplicate output file", `
[[output]]
name = "a"
file = "same.html"
categories = ["*"]

[[output]]
name = "b"
file = "same.html"
categories = ["tech"]
`, "same.html"},

		{"duplicate output name", `
[[output]]
name = "twin"
file = "one.html"
categories = ["*"]

[[output]]
name = "twin"
file = "two.html"
categories = ["tech"]
`, `"twin"`},

		{"bad timezone", `
timezone = "Not/AZone"
` + allOutput, "timezone"},

		{"duplicate feed url", allOutput + `
[[feed]]
url = "https://a.example/feed"
categories = ["x"]

[[feed]]
url = "https://a.example/feed"
categories = ["y"]
`, "duplicate feed url"},

		{"feed url required", allOutput + `
[[feed]]
categories = ["x"]
`, "url is required"},

		{"rewrite_host with scheme", allOutput + `
[[feed]]
url = "https://a.example/feed"
categories = ["x"]
rewrite_host = { "https://wrong.example" = "right.example" }
`, "rewrite_host"},

		{"unknown theme", `
theme = "sepia"
` + allOutput, "sepia"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfig(writeConfig(t, tc.toml))
			if ErrorCode(err) != EINVALID {
				t.Fatalf("want EINVALID, got %v", err)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("error does not identify the rule: want %q in %q", tc.wantMsg, err)
			}
		})
	}
}

func TestFeedTimezoneValidated(t *testing.T) {
	bad := `
[[feed]]
url = "https://x.example/feed"
timezone = "Mars/Olympus"

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`
	_, err := LoadConfig(writeConfig(t, bad))
	if ErrorCode(err) != EINVALID || !strings.Contains(err.Error(), "timezone") {
		t.Fatalf("want EINVALID naming timezone, got %v", err)
	}
	good := strings.Replace(bad, "Mars/Olympus", "America/Edmonton", 1)
	if _, err := LoadConfig(writeConfig(t, good)); err != nil {
		t.Fatalf("valid feed timezone rejected: %v", err)
	}
}

func TestNoCredentialsInValidationErrors(t *testing.T) {
	for _, u := range []string{"https://me:SECRET@x.example/f", "ftp://SECRET@x.example/f", "https://me:SECRET pw@x.example/f"} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "o", "c"
		c.Outputs = []OutputConf{{Name: "a", File: "a.html"}}
		c.Feeds = []FeedConf{{URL: u, Body: "nope"}}
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%q: %v", u, err)
		}
	}
}

func TestOutputPathSpellings(t *testing.T) {
	for _, f := range []string{"/a.html", "//a.html", "/firehose.html", "/style.css"} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "o", "c"
		c.Outputs = []OutputConf{{Name: "a", File: "a.html"}, {Name: "b", File: f}}
		if err := c.Validate(); err == nil {
			t.Errorf("%q accepted", f)
		}
	}
}

func TestOutputsStayInOutputDir(t *testing.T) {
	for file, ok := range map[string]bool{
		"../a.html": false, "/../a.html": false, "b/../../a.html": false, "..": false, "/": false,
		"a.html": true, "/a.html": true, "b/../a.html": true, "b/a.html": true, "..a.html": true,
	} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "out", "cache.db"
		c.Outputs = []OutputConf{{Name: "all", File: file}}
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("%q: %v", file, err)
		}
	}
}

func TestCategoriesFitTheCache(t *testing.T) {
	for cat, ok := range map[string]bool{"": false, " ": false, "a\nb": false, "a b": true, "santé": true} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "o", "c"
		c.Outputs = []OutputConf{{Name: "all", File: "a.html"}, {Name: "b", File: "b.html", Categories: []string{cat}}}
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("output %q: %v", cat, err)
		}
		c.Outputs = c.Outputs[:1]
		c.Feeds = []FeedConf{{URL: "https://x.example/f", Categories: []string{cat}}}
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("feed %q: %v", cat, err)
		}
	}
}

func TestRewriteHostWantsBareHostnames(t *testing.T) {
	for host, ok := range map[string]bool{
		"": false, "me@b.example": false, "b c.example": false, "b.example?x": false, "b.example#x": false,
		"b.example:80": false, "b.example/x": false,
		"b.example": true, "B.Example": true, "bücher.example": true, "10.0.0.1": true,
	} {
		for _, rules := range []map[string]string{{host: "ok.example"}, {"ok.example": host}} {
			c := DefaultConfig()
			c.Settings.OutputDir, c.Settings.CacheDB = "o", "c"
			c.Outputs = []OutputConf{{Name: "all", File: "a.html"}}
			c.Feeds = []FeedConf{{URL: "https://x.example/f", RewriteHost: rules}}
			if err := c.Validate(); (err == nil) != ok {
				t.Errorf("%q: %v", rules, err)
			}
		}
	}
}

func TestOutputsSpareTheCache(t *testing.T) {
	for _, x := range []struct {
		cache, file string
		ok          bool
	}{
		{"/out/cache.db", "cache.db", false},
		{"/out/sub/../cache.db", "/cache.db", false},
		{"file:/out/cache.db?mode=rwc", "cache.db", false},
		{"/out/style.css", "index.html", false},
		{"/var/cache.db", "cache.db", true},
		{"/out/cache.db", "index.html", true},
	} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "/out", x.cache
		c.Outputs = []OutputConf{{Name: "all", File: x.file}}
		if err := c.Validate(); (err == nil) != x.ok {
			t.Errorf("cache %s, file %s: %v", x.cache, x.file, err)
		}
	}
}

func TestNegativeFetchEveryRejected(t *testing.T) {
	c := DefaultConfig()
	c.Settings.OutputDir, c.Settings.CacheDB = "/out", "/cache.db"
	c.Outputs = []OutputConf{{Name: "all", File: "index.html"}}
	c.Feeds = []FeedConf{{URL: "https://x.example/f", FetchEvery: Duration(-1)}}
	if err := c.Validate(); err == nil {
		t.Error("accepted")
	}
}

func TestCategoryCheckAgreesWithPages(t *testing.T) {
	for _, tt := range []struct {
		page, feed string
		ok         bool
	}{
		{"News", "news", true},
		{"ΕΙΔΗΣΕΙΣ", "ειδησεις", true},  // final sigma
		{"Istanbul", "İstanbul", false}, // dotted I is another letter
	} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "/out", "/var/c.db"
		c.Outputs = []OutputConf{{Name: "a", File: "index.html", Categories: []string{tt.page}}}
		c.Feeds = []FeedConf{{URL: "https://e.example/f", Categories: []string{tt.feed}}}
		err := c.Validate()
		if (err == nil) != tt.ok {
			t.Errorf("page %q, feed %q: err = %v, want ok %v", tt.page, tt.feed, err, tt.ok)
		}
		if CategoriesIntersect(c.Feeds[0].Categories, c.Outputs[0].Categories) != tt.ok {
			t.Errorf("page %q, feed %q: page match differs", tt.page, tt.feed)
		}
	}
}

func TestFilesThatDifferInCase(t *testing.T) {
	for _, files := range [][]string{{"STYLE.CSS"}, {"Firehose.html"}, {"News.html", "news.html"}, {"Cache.DB"}} {
		c := DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "/out", "/out/cache.db"
		c.Outputs = nil
		for _, f := range files {
			c.Outputs = append(c.Outputs, OutputConf{Name: "n" + f, File: f})
		}
		if c.Validate() == nil {
			t.Errorf("%v accepted", files)
		}
	}
}

func TestRewriteHostKeysAreDistinct(t *testing.T) {
	c := DefaultConfig()
	c.Settings.OutputDir, c.Settings.CacheDB = "o", "c"
	c.Outputs = []OutputConf{{Name: "all", File: "a.html"}}
	c.Feeds = []FeedConf{{URL: "https://x.example/f", RewriteHost: map[string]string{"b.example": "c.example", "B.example": "d.example"}}}
	if err := c.Validate(); err == nil {
		t.Error("two rules for one host pass")
	}
}

func TestCheckRejectsSlips(t *testing.T) {
	config := func(category, url string, headers string) string {
		return "[settings]\noutput_dir = \"o\"\ncache_db = \"c\"\n[[output]]\nname = \"all\"\nfile = \"a.html\"\n" +
			"[[output]]\nname = \"t\"\nfile = \"t.html\"\ncategories = [\"" + category + "\"]\n" +
			"[[feed]]\nurl = \"" + url + "\"\nheaders = {" + headers + "}\n"
	}
	const feed, header = "https://x.example/f", `Cookie = "a"`
	for name, c := range map[string]struct {
		toml string
		ok   bool
	}{
		"fine":            {config("tech news", feed, header), true},
		"padded category": {config(" tech ", feed, header), false},
		"no scheme":       {config("tech", "//x.example/f", header), false},
		"header twice":    {config("tech", feed, header+`, cookie = "b"`), false},
	} {
		path := filepath.Join(t.TempDir(), "c.toml")
		if err := os.WriteFile(path, []byte(c.toml), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(path); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
