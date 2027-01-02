package firehose

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	// Provide writable output_dir and cache_db parents by pointing into dir.
	body = "[settings]\noutput_dir = " + q(filepath.Join(dir, "out")) +
		"\ncache_db = " + q(filepath.Join(dir, "cache.db")) + "\n" + body
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func q(s string) string { return `"` + s + `"` }

func TestLoadConfigDefaults(t *testing.T) {
	path := writeConfig(t, `
[[output]]
name = "all"
file = "index.html"
categories = ["*"]

[[feed]]
url = "https://a.example/feed"
categories = ["gov"]
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Settings.Body != BodyFull {
		t.Errorf("default body: got %q", cfg.Settings.Body)
	}
	if cfg.Settings.DisplayWindow.D() != 14*24*time.Hour {
		t.Errorf("default display_window: got %s", cfg.Settings.DisplayWindow.D())
	}
	if cfg.Settings.CacheRetention.D() != 30*24*time.Hour {
		t.Errorf("default cache_retention: got %s", cfg.Settings.CacheRetention.D())
	}
	if cfg.Fetch.Concurrency != defaultConcurrency {
		t.Errorf("default concurrency: got %d", cfg.Fetch.Concurrency)
	}
	if cfg.Location == nil {
		t.Error("location not resolved")
	}
	// On by default, so absent must not mean false.
	if !cfg.Settings.Typography || !cfg.Settings.ReadingTime || !cfg.Settings.Highlight {
		t.Errorf("bool defaults: typography=%v reading_time=%v highlight=%v (want all true)",
			cfg.Settings.Typography, cfg.Settings.ReadingTime, cfg.Settings.Highlight)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", cfg.Warnings)
	}
}

func TestLoadConfigExplicitFalseBoolsHonored(t *testing.T) {
	path := writeConfig(t, `
typography = false
reading_time = false
highlight = false

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Settings.Typography || cfg.Settings.ReadingTime || cfg.Settings.Highlight {
		t.Errorf("explicit false overridden: typography=%v reading_time=%v highlight=%v",
			cfg.Settings.Typography, cfg.Settings.ReadingTime, cfg.Settings.Highlight)
	}
}

func TestLoadConfigUnknownKeyWarns(t *testing.T) {
	path := writeConfig(t, `
excerpt_wordz = 40

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(cfg.Warnings) == 0 {
		t.Error("misspelled key produced no warning")
	}
}

func TestResolveBodyThreeTier(t *testing.T) {
	cases := []struct {
		settings, output, feed, want BodyScope
	}{
		{BodyFull, "", "", BodyFull},                                  // settings only
		{BodyFull, BodyExcerpt, "", BodyExcerpt},                      // output wins over settings
		{BodyFull, BodyExcerpt, BodyExcerptExpand, BodyExcerptExpand}, // feed wins over all
		{"", "", "", BodyFull},                                        // absolute default
	}
	for i, c := range cases {
		if got := ResolveBody(c.settings, c.output, c.feed); got != c.want {
			t.Errorf("case %d: got %q want %q", i, got, c.want)
		}
	}
}

func TestResolveExcerptImageThreeTier(t *testing.T) {
	if got := ResolveExcerptImage(ExcerptImageNone, ExcerptImageLead, ""); got != ExcerptImageLead {
		t.Errorf("output should win: got %q", got)
	}
	if got := ResolveExcerptImage(ExcerptImageLead, ExcerptImageLead, ExcerptImageNone); got != ExcerptImageNone {
		t.Errorf("feed should win: got %q", got)
	}
	if got := ResolveExcerptImage("", "", ""); got != ExcerptImageNone {
		t.Errorf("absolute default should be none: got %q", got)
	}
}

func TestToOutputsAppendsHealth(t *testing.T) {
	cfg := &Config{Outputs: []OutputConf{{Name: "all", File: "index.html", Categories: []string{"*"}}}}
	outs := cfg.ToOutputs()
	if len(outs) != 2 {
		t.Fatalf("want 2 outputs (incl health), got %d", len(outs))
	}
	health := outs[len(outs)-1]
	if !health.Health || health.InNav || health.File != "firehose.html" {
		t.Errorf("health output wrong: %+v", health)
	}
	if !outs[0].InNav {
		t.Error("regular output should be in nav")
	}
}

func TestPerHostSerialExplicitFalseHonored(t *testing.T) {
	path := writeConfig(t, `
[fetch]
per_host_serial = false

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Fetch.PerHostSerial {
		t.Error("explicit per_host_serial = false overridden")
	}
}

func TestSelfHostedFontsSuppressRemoteDefault(t *testing.T) {
	path := writeConfig(t, `
[fonts]
content_src = "/fonts/CrimsonPro.woff2"

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := cfg.FontsCSSURL(); got != "" {
		t.Errorf("self-hosted src must suppress the remote default: %q", got)
	}
}

func TestFontsCSSURLDefaultsRemote(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `
[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.FontsCSSURL(); got != defaultFontsCSSURL {
		t.Errorf("no fonts config: want remote default, got %q", got)
	}
}

func TestPerFeedDisplayWindow(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `
display_window = "336h"
cache_retention = "2160h"

[[output]]
name = "all"
file = "index.html"
categories = ["*"]

[[feed]]
url = "https://slow.example/feed"
categories = ["gov"]
display_window = "1440h"

[[feed]]
url = "https://fast.example/feed"
categories = ["tech"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.WindowFor(cfg.Feeds[0]); got != 1440*time.Hour {
		t.Errorf("override not resolved: %v", got)
	}
	if got := cfg.WindowFor(cfg.Feeds[1]); got != 336*time.Hour {
		t.Errorf("inherit broken: %v", got)
	}
	if got := cfg.MaxDisplayWindow(); got != 1440*time.Hour {
		t.Errorf("max window: %v", got)
	}
}

func TestPerFeedWindowExceedsRetentionRejected(t *testing.T) {
	_, err := LoadConfig(writeConfig(t, `
cache_retention = "720h"

[[output]]
name = "all"
file = "index.html"
categories = ["*"]

[[feed]]
url = "https://slow.example/feed"
categories = ["gov"]
display_window = "1440h"
`))
	if ErrorCode(err) != EINVALID {
		t.Fatalf("want EINVALID, got %v", err)
	}
}

// Categories compare without regard to case.
func TestCategoryCaseInsensitiveValidation(t *testing.T) {
	_, err := LoadConfig(writeConfig(t, `
[[output]]
name = "tech"
file = "tech.html"
categories = ["tech"]

[[feed]]
url = "https://a.example/feed"
categories = ["Tech"]
`))
	if err != nil {
		t.Fatalf("mixed-case category rejected: %v", err)
	}
}

// A config written by `firehose init` spells out the default stylesheet;
// uncommenting a src line there must be enough to self-host. A stylesheet the
// operator chose stays.
func TestSelfHostedFontsWithExplicitCSSURL(t *testing.T) {
	c := &Config{Fonts: FontConfig{CSSURL: defaultFontsCSSURL, ContentSrc: "/fonts/a.woff2"}}
	if got := c.FontsCSSURL(); got != "" {
		t.Errorf("default stylesheet still loaded: %q", got)
	}
	c.Fonts.CSSURL = "https://fonts.example/own.css"
	if got := c.FontsCSSURL(); got != c.Fonts.CSSURL {
		t.Errorf("chosen stylesheet dropped: %q", got)
	}
}

func TestEmptyFontsCSSURLMeansNone(t *testing.T) {
	cfg, err := LoadConfig(writeConfig(t, `
[fonts]
css_url = ""

[[output]]
name = "all"
file = "index.html"
categories = ["*"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.FontsCSSURL(); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestPageDisplayWindow(t *testing.T) {
	const h = time.Hour
	c := &Config{Settings: Settings{DisplayWindow: Duration(336 * h)}}
	for _, x := range []struct{ page, feed, want time.Duration }{
		{0, 0, 336 * h},
		{0, 720 * h, 720 * h},
		{72 * h, 0, 72 * h},
		{72 * h, 720 * h, 72 * h},
		{72 * h, 24 * h, 24 * h},
		{720 * h, 0, 720 * h},
	} {
		if got := c.WindowOn(&Output{DisplayWindow: x.page}, FeedConf{DisplayWindow: Duration(x.feed)}); got != x.want {
			t.Errorf("page %v, feed %v: got %v, want %v", x.page, x.feed, got, x.want)
		}
	}
	c.Outputs = []OutputConf{{DisplayWindow: Duration(720 * h)}}
	if got := c.MaxDisplayWindow(); got != 720*h {
		t.Errorf("widest: %v", got)
	}
	if out := c.ToOutputs()[0]; out.DisplayWindow != 720*h {
		t.Errorf("lost: %v", out.DisplayWindow)
	}
	for _, bad := range []string{"-1h", "721h"} {
		if _, err := LoadConfig(writeConfig(t, `
[[output]]
name = "all"
file = "index.html"
display_window = "`+bad+`"
`)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// Every option is in docs/config.md, in its section's table, and in the init config.
func TestEveryOptionIsDocumented(t *testing.T) {
	doc, err := os.ReadFile("docs/config.md")
	if err != nil {
		t.Fatal(err)
	}
	for heading, section := range map[string]any{
		"[settings]": Settings{}, "[fetch]": FetchConfig{}, "[fonts]": FontConfig{},
		"[[output]]": OutputConf{}, "[[feed]]": FeedConf{},
	} {
		_, table, _ := strings.Cut(string(doc), "\n## `"+heading+"`\n")
		table, _, _ = strings.Cut(table, "\n## ")
		_, sample, _ := strings.Cut(DefaultConfigTOML(), "\n"+heading)
		if strings.HasPrefix(heading, "[[") {
			sample = sample[strings.LastIndex(sample, "[[output]]")+1:]
		} else {
			sample, _, _ = strings.Cut(sample, "\n[")
		}
		typ := reflect.TypeOf(section)
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("toml"), ",")
			if name == "" || name == "-" {
				continue
			}
			if !strings.Contains(table, "\n| `"+name+"` ") {
				t.Errorf("docs/config.md: no %s under %s", name, heading)
			}
			if !regexp.MustCompile(`(?m)^(# )?` + name + ` *=`).MatchString(sample) {
				t.Errorf("firehose init: no %s under %s", name, heading)
			}
		}
	}
}

func TestFieldsConfig(t *testing.T) {
	load := func(fields string) (*Config, error) {
		path := filepath.Join(t.TempDir(), "config.toml")
		text := "[settings]\noutput_dir = \"/tmp/x\"\ncache_db = \"/tmp/x.db\"\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n" +
			"[[feed]]\nurl = \"https://x.example/a\"\n[feed.fields]\n" + fields + "\n[[feed]]\nurl = \"https://x.example/b\"\n"
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadConfig(path)
	}
	cfg, err := load("items = \"events\"\ntitle = \"{a.b} x\"\nlink = [\"u\", \"https://x.example/{id}\"]")
	if err != nil {
		t.Fatal(err)
	}
	if f := cfg.Feeds[0].Fields; f == nil || f.Items != "events" || len(f.Title) != 1 || len(f.Link) != 2 || len(cfg.Warnings) > 0 {
		t.Errorf("got %+v, warnings %v", f, cfg.Warnings)
	}
	if cfg.Feeds[1].Fields != nil {
		t.Error("the next feed has fields too")
	}
	if cfg, err := load("title = \"a\"\ntilte = \"b\""); err != nil || len(cfg.Warnings) != 1 {
		t.Errorf("a misspelled field: %v", err)
	}
	for _, bad := range []string{"items = \"events\"", "title = \"{a\"", "title = \"\"", "title = 3", "title = [\"a\", 3]"} {
		if _, err := load(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}
