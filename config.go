package firehose

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the decoded TOML configuration.
type Config struct {
	Settings Settings     `toml:"settings"`
	Fetch    FetchConfig  `toml:"fetch"`
	Fonts    FontConfig   `toml:"fonts"`
	Outputs  []OutputConf `toml:"output"`
	Feeds    []FeedConf   `toml:"feed"`

	// Location is the resolved Timezone. Dates are parsed and shown in it.
	Location *time.Location `toml:"-"`

	// Warnings are problems that don't stop a run, such as unknown keys.
	Warnings []string `toml:"-"`
}

// Settings holds global defaults and paths.
type Settings struct {
	OutputDir          string       `toml:"output_dir"`
	CacheDB            string       `toml:"cache_db"`
	DisplayWindow      Duration     `toml:"display_window"`  // how far back stories show
	CacheRetention     Duration     `toml:"cache_retention"` // how long the cache remembers them
	Timezone           string       `toml:"timezone"`        // IANA name; resolved into Location
	Body               BodyScope    `toml:"body"`
	ExcerptWords       int          `toml:"excerpt_words"`
	ExcerptImage       ExcerptImage `toml:"excerpt_image"`
	Typography         bool         `toml:"typography"`
	ReadingTime        bool         `toml:"reading_time"`
	Highlight          bool         `toml:"highlight"`       // only code that declares its language
	Dedupe             bool         `toml:"dedupe"`          // show a story that several feeds carry once
	Theme              string       `toml:"theme"`           // auto | light | dark; the reader's toggle wins
	HighlightTheme     string       `toml:"highlight_theme"` // chroma style, light mode
	HighlightThemeDark string       `toml:"highlight_theme_dark"`
	LinksNewTab        bool         `toml:"links_new_tab"` // open story links in a new tab

	// MaxItems is the most stories one feed may have on a page; 0 is no limit.
	MaxItems int `toml:"max_items"`

	// Atom is what the pages' Atom feeds carry. They need BaseURL, the address
	// output_dir is served at.
	Atom    AtomScope `toml:"atom"`
	BaseURL string    `toml:"base_url"`

	// AtomItems is the most stories an Atom feed carries; 0 is no limit.
	AtomItems int `toml:"atom_items"`

	// NoteTemplate, when set, gives each story a "note" link: this address with
	// {title} and {url} filled in. Meant for a CMS's new-post form.
	NoteTemplate string `toml:"note_template"`
}

// FetchConfig holds the settings for fetching politely.
type FetchConfig struct {
	Concurrency   int      `toml:"concurrency"`
	PerHostSerial bool     `toml:"per_host_serial"`
	Timeout       Duration `toml:"timeout"`
	UserAgent     string   `toml:"user_agent"`

	// AcceptLanguage is sent with every request unless empty. Some CDNs take its
	// absence for a bot.
	AcceptLanguage string `toml:"accept_language"`
}

// FontConfig names the fonts for content and for the rest of the page, and where
// they come from: a remote stylesheet, or self-hosted files, which win.
type FontConfig struct {
	ContentFamily string `toml:"content_family"`
	ChromeFamily  string `toml:"chrome_family"`

	// CSSURL is a remote font stylesheet. See Config.FontsCSSURL for the default.
	// Change it along with the families.
	CSSURL string `toml:"css_url"`

	// Self-hosted font files. Setting either turns off the default stylesheet.
	ContentSrc string `toml:"content_src"`
	ChromeSrc  string `toml:"chrome_src"`

	// noRemote records that css_url was set to "".
	noRemote bool
}

// OutputConf is one [[output]]: a page.
type OutputConf struct {
	Name         string       `toml:"name"`
	File         string       `toml:"file"`
	Title        string       `toml:"title"`
	Categories   []string     `toml:"categories"`
	Body         BodyScope    `toml:"body"`
	ExcerptImage ExcerptImage `toml:"excerpt_image"`
	ReadingTime  *bool        `toml:"reading_time"`
	Atom         AtomScope    `toml:"atom"`
	AtomItems    *int         `toml:"atom_items"`

	// DisplayWindow also limits feeds that have a longer one. Zero: as in settings.
	DisplayWindow Duration `toml:"display_window"`
}

// FeedConf is one [[feed]].
type FeedConf struct {
	URL            string            `toml:"url"`
	Title          string            `toml:"title"` // wins over the feed's own
	Categories     []string          `toml:"categories"`
	Body           BodyScope         `toml:"body"`
	ExcerptImage   ExcerptImage      `toml:"excerpt_image"`
	Atom           AtomScope         `toml:"atom"`
	MaxItems       *int              `toml:"max_items"`
	CurrentOnly    bool              `toml:"current_only"` // show what the feed lists now, whatever its age
	Exclude        []string          `toml:"exclude"`
	Include        []string          `toml:"include"`
	StripSelectors []string          `toml:"strip_selectors"`
	DisplayWindow  Duration          `toml:"display_window"` // zero: as in settings
	RewriteHost    map[string]string `toml:"rewrite_host"`   // wrong host -> right host, in links and GUIDs
	IncludeURL     []string          `toml:"include_url"`    // keep stories whose link contains one of these
	Timezone       string            `toml:"timezone"`       // of dates that come without a zone
	ExcludeURL     []string          `toml:"exclude_url"`    // drop stories whose link contains one of these

	// Fields is for JSON that isn't a feed.
	Fields *Fields `toml:"fields"`

	// For sites that refuse firehose's usual request.
	UserAgent string            `toml:"user_agent"`
	Headers   map[string]string `toml:"headers"`

	// FetchEvery spaces out fetches of this feed; zero fetches it every run.
	FetchEvery Duration `toml:"fetch_every"`
}

// Duration is a time.Duration written as "336h" or "20s" in the config.
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler for TOML decoding.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return Errorf(EINVALID, "invalid duration %q: %v", string(text), err)
	}
	*d = Duration(v)
	return nil
}

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Defaults for options left unset.

const (
	defaultConcurrency    = 8
	defaultTimeout        = 20 * time.Second
	defaultUserAgent      = "firehose/1.0 (+https://github.com/mwyvr/firehose)"
	defaultAcceptLanguage = "en"
	defaultContentFamily  = "Crimson Pro"
	defaultChromeFamily   = "IBM Plex Sans"
	// defaultFontsCSSURL serves the two default families above.
	defaultFontsCSSURL = "https://fonts.googleapis.com/css2?family=Crimson+Pro:ital,wght@0,400;0,600;1,400;1,600&family=IBM+Plex+Sans:wght@400;600&display=swap"
)

// LoadConfig reads the config at path over the defaults and validates it.
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, Errorf(EINVALID, "decoding config %s: %v", path, err)
	}
	cfg.Fonts.noRemote = md.IsDefined("fonts", "css_url") && cfg.Fonts.CSSURL == ""

	// misspelled, misplaced, or unknown keys are not fatal; several feeds may
	// have the same one
	unused := md.Undecoded()
	for _, key := range unused {
		inUnused := slices.ContainsFunc(unused, func(k toml.Key) bool {
			return len(k) < len(key) && slices.Equal(k, key[:len(k)])
		})
		if inUnused {
			continue // its section has the warning
		}
		if w := unusedKey(key); !slices.Contains(cfg.Warnings, w) {
			cfg.Warnings = append(cfg.Warnings, w)
		}
	}

	// A bare absolute path is a local feed; //host/path is a web address without
	// its scheme.
	for i, fc := range cfg.Feeds {
		if strings.HasPrefix(fc.URL, "/") && !strings.HasPrefix(fc.URL, "//") {
			cfg.Feeds[i].URL = "file://" + fc.URL
		}
	}

	if err := cfg.resolveLocation(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// WindowFor is how far back a feed's stories show: its own display_window, else
// the one in settings.
func (c *Config) WindowFor(fc FeedConf) time.Duration {
	if fc.DisplayWindow.D() > 0 {
		return fc.DisplayWindow.D()
	}
	return c.Settings.DisplayWindow.D()
}

// WindowOn is how far back a feed's stories show on a page: the feed's own window,
// up to the page's.
func (c *Config) WindowOn(out *Output, fc FeedConf) time.Duration {
	page, own := out.DisplayWindow, fc.DisplayWindow.D()
	switch {
	case page <= 0:
		return c.WindowFor(fc)
	case own <= 0:
		return page
	}
	return min(own, page)
}

// MaxItemsFor resolves how many stories a feed may have on a page.
func (c *Config) MaxItemsFor(fc FeedConf) int {
	return orDefault(fc.MaxItems, c.Settings.MaxItems)
}

func orDefault(override *int, def int) int {
	if override != nil {
		return *override
	}
	return def
}

// MaxDisplayWindow is the widest window of any feed or page. One query fetches that
// much; rendering then narrows it per feed.
func (c *Config) MaxDisplayWindow() time.Duration {
	w := c.Settings.DisplayWindow.D()
	for _, fc := range c.Feeds {
		w = max(w, fc.DisplayWindow.D())
	}
	for _, o := range c.Outputs {
		w = max(w, o.DisplayWindow.D())
	}
	return w
}

// FeedConfByURL maps each configured feed's URL to its settings.
func (c *Config) FeedConfByURL() map[string]FeedConf {
	byURL := make(map[string]FeedConf, len(c.Feeds))
	for _, fc := range c.Feeds {
		byURL[fc.URL] = fc
	}
	return byURL
}

// FontsCSSURL is the remote font stylesheet to use, or "" for none. Self-hosted
// fonts turn off the default one, even where `firehose init` wrote it out.
func (c *Config) FontsCSSURL() string {
	switch {
	case c.Fonts.CSSURL != "" && c.Fonts.CSSURL != defaultFontsCSSURL:
		return c.Fonts.CSSURL
	case c.Fonts.noRemote || c.Fonts.ContentSrc != "" || c.Fonts.ChromeSrc != "":
		return ""
	}
	return defaultFontsCSSURL
}

// resolveLocation sets Location from Timezone, or to local time without one.
func (c *Config) resolveLocation() error {
	if c.Settings.Timezone == "" {
		c.Location = time.Local
		return nil
	}
	loc, err := time.LoadLocation(c.Settings.Timezone)
	if err != nil {
		return Errorf(EINVALID, "invalid timezone %q: %v", c.Settings.Timezone, err)
	}
	c.Location = loc
	return nil
}

// What the config accepts.
var validBodyScopes = map[BodyScope]bool{
	BodyTitle: true, BodyExcerpt: true, BodyFull: true, BodyExcerptExpand: true,
}

var validExcerptImages = map[ExcerptImage]bool{
	ExcerptImageLead: true, ExcerptImageNone: true,
}

var validAtomScopes = map[AtomScope]bool{
	AtomNone: true, AtomTitle: true, AtomExcerpt: true, AtomFull: true,
}

// ToOutputs returns the configured pages, followed by the health page.
func (c *Config) ToOutputs() []*Output {
	outs := make([]*Output, 0, len(c.Outputs)+1)
	for i := range c.Outputs {
		oc := &c.Outputs[i]
		outs = append(outs, &Output{
			Name:          oc.Name,
			File:          oc.File,
			Title:         oc.Title,
			Categories:    oc.Categories,
			Body:          oc.Body,
			ExcerptImage:  oc.ExcerptImage,
			ReadingTime:   oc.ReadingTime,
			Atom:          ResolveAtom(c.Settings.Atom, oc.Atom, ""),
			AtomItems:     orDefault(oc.AtomItems, c.Settings.AtomItems),
			DisplayWindow: oc.DisplayWindow.D(),
			InNav:         true,
		})
	}
	outs = append(outs, &Output{
		Name:   "health",
		File:   "firehose.html",
		Title:  "firehose",
		InNav:  false,
		Health: true,
	})
	return outs
}

// ToFeeds returns the configured feeds.
func (c *Config) ToFeeds() []*Feed {
	feeds := make([]*Feed, 0, len(c.Feeds))
	for i := range c.Feeds {
		fc := &c.Feeds[i]
		feeds = append(feeds, &Feed{
			URL:            fc.URL,
			Title:          fc.Title,
			Categories:     fc.Categories,
			Exclude:        fc.Exclude,
			Include:        fc.Include,
			StripSelectors: fc.StripSelectors,
			CurrentOnly:    fc.CurrentOnly,
			Fields:         fc.Fields,
			UserAgent:      fc.UserAgent,
			Headers:        fc.Headers,
		})
	}
	return feeds
}

// ResolveBody picks the feed's setting, else the output's, else settings'.
func ResolveBody(settings, output, feed BodyScope) BodyScope {
	if feed != "" {
		return feed
	}
	if output != "" {
		return output
	}
	if settings != "" {
		return settings
	}
	return BodyFull
}

// ResolveAtom does the same for atom.
func ResolveAtom(settings, output, feed AtomScope) AtomScope {
	return cmp.Or(feed, output, settings, AtomNone)
}

// ResolveExcerptImage does the same for excerpt_image.
func ResolveExcerptImage(settings, output, feed ExcerptImage) ExcerptImage {
	if feed != "" {
		return feed
	}
	if output != "" {
		return output
	}
	if settings != "" {
		return settings
	}
	return ExcerptImageNone
}
