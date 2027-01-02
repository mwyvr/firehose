package firehose

import (
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// reservedFiles are written to output_dir on every run; an output with one of
// these names would overwrite it, or be overwritten.
var reservedFiles = map[string]bool{
	"firehose.html":                    true,
	"style.css":                        true,
	"river.js":                         true,
	"favicon.svg":                      true,
	"favicon.ico":                      true,
	"apple-touch-icon.png":             true,
	"apple-touch-icon-precomposed.png": true,
}

// Validate returns the first problem it finds in the config.
func (c *Config) Validate() error {
	s := c.Settings
	if s.OutputDir == "" {
		return Errorf(EINVALID, "settings.output_dir is required")
	}
	if s.CacheDB == "" {
		return Errorf(EINVALID, "settings.cache_db is required")
	}
	if s.DisplayWindow <= 0 {
		return Errorf(EINVALID, "settings.display_window must be greater than zero, got %s", s.DisplayWindow.D())
	}
	if c.Fetch.Timeout <= 0 {
		return Errorf(EINVALID, "fetch.timeout must be greater than zero, got %s (a stalled server would block the run)", c.Fetch.Timeout.D())
	}
	if s.CacheRetention.D() < s.DisplayWindow.D() {
		return Errorf(EINVALID,
			"cache_retention (%s) must be >= display_window (%s): retention shorter than the display window causes re-published old items to reappear",
			s.CacheRetention.D(), s.DisplayWindow.D())
	}
	if !validBodyScopes[s.Body] {
		return Errorf(EINVALID, "settings.body %q invalid (want title|excerpt|full|excerpt+expand)", s.Body)
	}
	if !validExcerptImages[s.ExcerptImage] {
		return Errorf(EINVALID, "settings.excerpt_image %q invalid (want lead|none)", s.ExcerptImage)
	}
	if s.ExcerptWords < 1 {
		return Errorf(EINVALID, "settings.excerpt_words must be >= 1")
	}

	if s.MaxItems < 0 || s.AtomItems < 0 {
		return Errorf(EINVALID, "settings.max_items and settings.atom_items must not be negative (0 means no limit)")
	}
	if s.Atom != "" && !validAtomScopes[s.Atom] {
		return Errorf(EINVALID, "settings.atom %q invalid (want none|title|excerpt|full)", s.Atom)
	}
	if s.BaseURL != "" && !validBaseURL(s.BaseURL) {
		return Errorf(EINVALID, "settings.base_url %q must be an http or https address without a user, query, or fragment", PublicURL(s.BaseURL))
	}

	if len(c.Outputs) == 0 {
		return Errorf(EINVALID, "at least one [[output]] is required")
	}

	// Check each page, and note which categories the pages show.
	seenFile := map[string]string{} // sameFile -> output name
	cacheFile := sameFile(s.cacheInOutputDir())
	if reservedFiles[cacheFile] {
		return Errorf(EINVALID, "settings.cache_db %q is a file firehose writes to output_dir", s.CacheDB)
	}
	seenName := map[string]bool{}
	var selected []string // categories on some page
	haveAll := false

	for i := range c.Outputs {
		o := &c.Outputs[i]
		if o.Name == "" {
			return Errorf(EINVALID, "output[%d]: name is required", i)
		}
		if seenName[o.Name] {
			return Errorf(EINVALID, "duplicate output name %q", o.Name)
		}
		seenName[o.Name] = true

		if o.File == "" {
			return Errorf(EINVALID, "output %q: file is required", o.Name)
		}
		// The file as it will be written, however it is spelled.
		target := filepath.Join(".", o.File)
		if !filepath.IsLocal(target) || target == "." {
			return Errorf(EINVALID, "output %q: file %q must be inside output_dir", o.Name, o.File)
		}
		target = sameFile(target)
		if prev, dup := seenFile[target]; dup {
			return Errorf(EINVALID, "outputs %q and %q both write file %q", prev, o.Name, o.File)
		}
		if reservedFiles[target] {
			return Errorf(EINVALID, "output %q: file %q is written by firehose itself", o.Name, o.File)
		}
		if target == cacheFile {
			return Errorf(EINVALID, "output %q: file %q would overwrite cache_db", o.Name, o.File)
		}
		seenFile[target] = o.Name

		if o.Body != "" && !validBodyScopes[o.Body] {
			return Errorf(EINVALID, "output %q: body %q invalid", o.Name, o.Body)
		}
		if o.ExcerptImage != "" && !validExcerptImages[o.ExcerptImage] {
			return Errorf(EINVALID, "output %q: excerpt_image %q invalid", o.Name, o.ExcerptImage)
		}
		if o.Atom != "" && !validAtomScopes[o.Atom] {
			return Errorf(EINVALID, "output %q: atom %q invalid (want none|title|excerpt|full)", o.Name, o.Atom)
		}
		if orDefault(o.AtomItems, 0) < 0 {
			return Errorf(EINVALID, "output %q: atom_items must not be negative (0 means no limit)", o.Name)
		}
		if o.DisplayWindow < 0 {
			return Errorf(EINVALID, "output %q: display_window must not be negative, got %s", o.Name, o.DisplayWindow.D())
		}
		if o.DisplayWindow.D() > s.CacheRetention.D() {
			return Errorf(EINVALID, "output %q: display_window %s exceeds cache_retention %s", o.Name, o.DisplayWindow.D(), s.CacheRetention.D())
		}

		if len(o.Categories) == 0 {
			haveAll = true
		}
		for _, cat := range o.Categories {
			if !validCategory(cat) {
				return Errorf(EINVALID, "output %q: category %q must not be blank, contain a line break, or start or end with a space", o.Name, cat)
			}
			if cat == "*" {
				haveAll = true
			} else {
				selected = append(selected, cat)
			}
		}
	}

	// Now that every page's file is known, check the Atom feeds' files.
	for i := range c.Outputs {
		o := &c.Outputs[i]
		if ResolveAtom(s.Atom, o.Atom, "") == AtomNone {
			continue
		}
		if s.BaseURL == "" {
			return Errorf(EINVALID, "output %q: atom needs settings.base_url, the address output_dir is served at", o.Name)
		}
		target := sameFile(atomFile(o.File))
		if prev, dup := seenFile[target]; dup {
			return Errorf(EINVALID, "output %q: its Atom feed %q would overwrite a file of output %q", o.Name, target, prev)
		}
		if reservedFiles[target] {
			return Errorf(EINVALID, "output %q: its Atom feed %q is a file firehose itself writes", o.Name, target)
		}
		if target == cacheFile {
			return Errorf(EINVALID, "output %q: its Atom feed %q would overwrite cache_db", o.Name, target)
		}
		seenFile[target] = o.Name
	}

	// Some page must show each feed, or it would be fetched and never seen.
	switch c.Settings.Theme {
	case "auto", "light", "dark":
	default:
		return Errorf(EINVALID, "settings.theme %q: want auto, light, or dark", c.Settings.Theme)
	}

	for _, fc := range c.Feeds {
		if fc.DisplayWindow < 0 {
			return Errorf(EINVALID, "feed %s: display_window must not be negative, got %s", PublicURL(fc.URL), fc.DisplayWindow.D())
		}
		if d := fc.DisplayWindow.D(); d > 0 && d > c.Settings.CacheRetention.D() {
			return Errorf(EINVALID,
				"feed %s: display_window %s exceeds cache_retention %s (items would be purged before they could render)",
				PublicURL(fc.URL), fc.DisplayWindow.D(), c.Settings.CacheRetention.D())
		}
		if orDefault(fc.MaxItems, 0) < 0 {
			return Errorf(EINVALID, "feed %s: max_items must not be negative (0 means no limit)", PublicURL(fc.URL))
		}
		if fc.Fields != nil {
			if err := fc.Fields.validate(); err != nil {
				return Errorf(EINVALID, "feed %s: %s", PublicURL(fc.URL), err.Message)
			}
		}
		if fc.FetchEvery < 0 {
			return Errorf(EINVALID, "feed %s: fetch_every must not be negative, got %s", PublicURL(fc.URL), fc.FetchEvery.D())
		}
		if fc.Timezone != "" {
			if _, err := time.LoadLocation(fc.Timezone); err != nil {
				return Errorf(EINVALID, "feed %s: timezone %q: %v", PublicURL(fc.URL), fc.Timezone, err)
			}
		}
	}

	seenFeed := map[string]bool{}
	for i := range c.Feeds {
		fd := &c.Feeds[i]
		if fd.URL == "" {
			return Errorf(EINVALID, "feed[%d]: url is required", i)
		}
		seenHost := map[string]bool{}
		for from, to := range fd.RewriteHost {
			if !bareHostname(from) || !bareHostname(to) {
				return Errorf(EINVALID,
					"feed %s: rewrite_host entries must map bare hostname to bare hostname, got %q = %q",
					PublicURL(fd.URL), from, to)
			}
			host := strings.ToLower(from)
			if seenHost[host] {
				return Errorf(EINVALID, "feed %s: rewrite_host lists %q twice", PublicURL(fd.URL), host)
			}
			seenHost[host] = true
		}
		seenHeader := map[string]bool{}
		for name := range fd.Headers {
			name = strings.ToLower(name)
			if seenHeader[name] {
				return Errorf(EINVALID, "feed %s: headers lists %q twice", PublicURL(fd.URL), name)
			}
			seenHeader[name] = true
		}
		if IsLocalFeed(fd.URL) && !strings.HasPrefix(LocalFeedPath(fd.URL), "/") {
			return Errorf(EINVALID,
				"feed %s: local feed path must be absolute (the systemd unit's working directory is not yours)", PublicURL(fd.URL))
		}
		if !IsLocalFeed(fd.URL) {
			u, err := url.Parse(fd.URL)
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return Errorf(EINVALID, "feed %q: url must be an http, https or file:// address", PublicURL(fd.URL))
			}
		}
		if seenFeed[fd.URL] {
			return Errorf(EINVALID, "duplicate feed url %s", PublicURL(fd.URL))
		}
		seenFeed[fd.URL] = true
		if fd.Body != "" && !validBodyScopes[fd.Body] {
			return Errorf(EINVALID, "feed %s: body %q invalid", PublicURL(fd.URL), fd.Body)
		}
		if fd.ExcerptImage != "" && !validExcerptImages[fd.ExcerptImage] {
			return Errorf(EINVALID, "feed %s: excerpt_image %q invalid", PublicURL(fd.URL), fd.ExcerptImage)
		}
		if fd.Atom != "" && !validAtomScopes[fd.Atom] {
			return Errorf(EINVALID, "feed %s: atom %q invalid (want none|title|excerpt|full)", PublicURL(fd.URL), fd.Atom)
		}
		for _, cat := range fd.Categories {
			if !validCategory(cat) {
				return Errorf(EINVALID, "feed %s: category %q must not be blank, contain a line break, or start or end with a space", PublicURL(fd.URL), cat)
			}
		}
		if !haveAll {
			if len(fd.Categories) == 0 {
				return Errorf(EINVALID, "feed %s: has no categories and there is no ALL river to show it", PublicURL(fd.URL))
			}
			for _, cat := range fd.Categories {
				if !ContainsCategory(selected, cat) {
					return Errorf(EINVALID,
						"feed %s: category %q is not selected by any output and there is no ALL river",
						PublicURL(fd.URL), cat)
				}
			}
		}
	}

	return nil
}

// sameFile is path in one case: a Mac or Windows disk treats STYLE.CSS and
// style.css as one file.
func sameFile(path string) string { return strings.ToLower(path) }

// cacheInOutputDir is cache_db relative to output_dir, or "" if that can't be told.
func (s Settings) cacheInOutputDir() string {
	name, _, _ := strings.Cut(strings.TrimPrefix(s.CacheDB, "file:"), "?")
	if !strings.HasPrefix(s.CacheDB, "file:") {
		name = s.CacheDB
	}
	dir, err := filepath.Abs(s.OutputDir)
	if err != nil {
		return ""
	}
	db, err := filepath.Abs(name)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(dir, db)
	if err != nil {
		return ""
	}
	return rel
}

// validCategory reports whether s can match, and whether the cache, which stores a
// feed's categories one per line, can hold it.
func validCategory(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && !strings.Contains(s, "\n")
}

// validBaseURL reports whether page addresses can be built on s.
func validBaseURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		u.User == nil && !strings.ContainsAny(s, "?#")
}

// bareHostname reports whether s is a host with no user, port, or path.
func bareHostname(s string) bool {
	u, err := url.Parse("http://" + s)
	return err == nil && s != "" && u.Host == s && !strings.Contains(s, ":")
}
