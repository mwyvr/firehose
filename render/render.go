// Package render turns stored items into the static site: a page per output, their
// Atom feeds, the health page, and the stylesheet, script, and icons.
//
// The same items always make the same pages. Times are written out in full
// (river.js makes them relative in the browser), and each story's anchor comes from
// its own identity, so it survives a rebuilt cache.
package render

import (
	"cmp"
	"context"
	"embed"
	"html/template"
	ttemplate "text/template"
	"time"

	"github.com/alecthomas/chroma/v2/styles"
	"github.com/mwyvr/firehose"
)

//go:embed templates/*.tmpl assets/*
var embedded embed.FS

// timeDisplay shows the full time. "3h ago" would change the page at every run.
const timeDisplay = "Jan 2, 2006 15:04"

// dayDisplay heads each day on a page.
const dayDisplay = "Monday, January 2"

// Renderer writes the site for one run.
type Renderer struct {
	cfg   *firehose.Config
	items firehose.ItemService
	feeds firehose.FeedService

	river  *template.Template
	health *template.Template

	// css is a text/template because html/template would mangle the font address.
	css *ttemplate.Template

	// Now can be replaced in tests.
	Now func() time.Time
}

// New parses the templates and returns a Renderer.
func New(cfg *firehose.Config, items firehose.ItemService, feeds firehose.FeedService) (*Renderer, error) {
	r := &Renderer{cfg: cfg, items: items, feeds: feeds, Now: time.Now}
	var err error
	if r.river, err = template.ParseFS(embedded, "templates/river.tmpl"); err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "render: parse river template: %v", err)
	}
	if r.health, err = template.ParseFS(embedded, "templates/health.tmpl"); err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "render: parse health template: %v", err)
	}
	if r.css, err = ttemplate.ParseFS(embedded, "assets/style.css.tmpl"); err != nil {
		return nil, firehose.Errorf(firehose.EINTERNAL, "render: parse css template: %v", err)
	}
	if cfg.Settings.Highlight {
		for _, name := range []string{cfg.Settings.HighlightTheme, cfg.Settings.HighlightThemeDark} {
			if _, ok := styles.Registry[name]; !ok {
				return nil, firehose.Errorf(firehose.EINVALID,
					"render: unknown chroma style %q (see chroma's style gallery for names)", name)
			}
		}
	}
	return r, nil
}

// feedMeta is what rendering an item needs to know of its feed.
type feedMeta struct {
	title string
	conf  firehose.FeedConf
}

// RenderAll writes the whole site.
func (r *Renderer) RenderAll(ctx context.Context) error {
	if err := r.writeAssets(); err != nil {
		return err
	}
	meta, err := r.feedMeta(ctx)
	if err != nil {
		return err
	}
	outputs := r.cfg.ToOutputs()
	nav := buildNav(outputs)
	for _, out := range outputs {
		if out.Health {
			if err := r.renderHealth(ctx, out, nav); err != nil {
				return err
			}
			continue
		}
		if err := r.renderRiver(ctx, out, nav, meta); err != nil {
			return err
		}
	}
	return nil
}

func buildNav(outputs []*firehose.Output) []navLink {
	var nav []navLink
	for _, o := range outputs {
		if !o.InNav {
			continue
		}
		nav = append(nav, navLink{Title: outputTitle(o), File: o.File})
	}
	return nav
}

// outputTitle is the output's title, or its name when none is set.
func outputTitle(o *firehose.Output) string {
	return cmp.Or(o.Title, o.Name)
}

// feedMeta returns the feedMeta of every stored feed, by ID.
func (r *Renderer) feedMeta(ctx context.Context) (map[int64]feedMeta, error) {
	stored, err := r.feeds.FindFeeds(ctx, firehose.FeedFilter{})
	if err != nil {
		return nil, err
	}
	byURL := r.cfg.FeedConfByURL()
	meta := map[int64]feedMeta{}
	for _, f := range stored {
		meta[f.ID] = feedMeta{title: f.Title, conf: byURL[f.URL]}
	}
	return meta, nil
}

// themeAttr is the theme the config forces, or "" to follow the reader's system.
func (r *Renderer) themeAttr() string {
	if t := r.cfg.Settings.Theme; t == "light" || t == "dark" {
		return t
	}
	return ""
}

// siteTitle starts the title of every page.
const siteTitle = "firehose"
