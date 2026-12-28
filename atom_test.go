package firehose

import (
	"strings"
	"testing"
)

func TestAtomValidation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(*Config)
		wantErr string // "" for valid
	}{
		{"off without base_url", func(c *Config) {}, ""},
		{"on", func(c *Config) { c.Settings.Atom = AtomFull; c.Settings.BaseURL = "https://x.example" }, ""},
		{"on for one page", func(c *Config) { c.Outputs[0].Atom = AtomTitle }, "base_url"},
		{"off for the only page", func(c *Config) { c.Settings.Atom = AtomFull; c.Outputs[0].Atom = AtomNone }, ""},
		{"bad setting", func(c *Config) { c.Settings.Atom = "yes" }, "settings.atom"},
		{"bad output", func(c *Config) { c.Outputs[0].Atom = "excerpt+expand" }, `output "all": atom`},
		{"bad feed", func(c *Config) { c.Feeds[0].Atom = "yes" }, "feed https://a.example/feed: atom"},
		{"no scheme", func(c *Config) { c.Settings.BaseURL = "x.example" }, "settings.base_url"},
		{"wrong scheme", func(c *Config) { c.Settings.BaseURL = "ftp://x.example/" }, "settings.base_url"},
		{"query", func(c *Config) { c.Settings.BaseURL = "https://x.example/?a=b" }, "settings.base_url"},
		{"password", func(c *Config) { c.Settings.BaseURL = "https://u:hunter2@x.example/" }, "settings.base_url"},
		{"page is its feed", func(c *Config) { atomOn(c); c.Outputs[0].File = "index.xml" }, "overwrite a file"},
		{"another page", func(c *Config) {
			atomOn(c)
			c.Outputs = append(c.Outputs, OutputConf{Name: "x", File: "index.xml", Atom: AtomNone})
		}, "overwrite a file"},
		{"two pages, one feed", func(c *Config) {
			atomOn(c)
			c.Outputs = append(c.Outputs, OutputConf{Name: "x", File: "/index.htm"})
		}, "overwrite a file"},
		{"negative atom_items", func(c *Config) { c.Settings.AtomItems = -1 }, "atom_items"},
		{"negative max_items", func(c *Config) { c.Settings.MaxItems = -1 }, "max_items"},
		{"negative page atom_items", func(c *Config) { c.Outputs[0].AtomItems = new(-1) }, "atom_items"},
		{"negative feed max_items", func(c *Config) { c.Feeds[0].MaxItems = new(-1) }, "max_items"},
		{"the cache", func(c *Config) { atomOn(c); c.Settings.CacheDB = "/out/index.xml" }, "overwrite cache_db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Settings.OutputDir, cfg.Settings.CacheDB = "/out", "/cache.db"
			cfg.Outputs = []OutputConf{{Name: "all", File: "index.html"}}
			cfg.Feeds = []FeedConf{{URL: "https://a.example/feed"}}
			tc.edit(cfg)
			err := cfg.Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Errorf("rejected: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("err = %v, want one naming %q", err, tc.wantErr)
			case err != nil && strings.Contains(err.Error(), "hunter2"):
				t.Errorf("the error gives away the password: %v", err)
			}
		})
	}
}

func atomOn(c *Config) {
	c.Settings.Atom, c.Settings.BaseURL = AtomFull, "https://x.example/"
}

func TestAtomFile(t *testing.T) {
	for file, want := range map[string]string{
		"index.html": "index.xml", "/a/b.html": "a/b.xml", "v1.2/news": "v1.2/news.xml",
	} {
		if got := (&Output{File: file, Atom: AtomFull}).AtomFile(); got != want {
			t.Errorf("AtomFile(%q) = %q, want %q", file, got, want)
		}
	}
	if got := (&Output{File: "index.html", Atom: AtomNone}).AtomFile(); got != "" {
		t.Errorf("a page without a feed names %q", got)
	}
}
