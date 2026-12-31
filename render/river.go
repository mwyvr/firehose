package render

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"crypto/sha256"
	"encoding/hex"

	"github.com/mwyvr/firehose"
)

// navLink is one menu entry.
type navLink struct {
	Title   string
	File    string
	Current bool
}

// itemView is an item as the template needs it.
type itemView struct {
	ID       string
	Title    string
	URL      string
	HasLink  bool
	Section  string
	Datetime string
	Display  string
	FullTime string
	Source   string
	Day      string // set on the first story of each day
	AlsoVia  string // other feeds that carried the story
	AlsoAll  string // all of them, if AlsoVia is cut short
	Author   string
	ReadMins int
	NoteURL  template.URL // template.URL, so the operator can use any scheme
	BodyHTML template.HTML
	Teaser   bool // small screens may cut the body, as the link has the rest
	Expand   bool
	FullHTML template.HTML
}

// pageView is what the page template gets.
type pageView struct {
	SiteTitle   string
	Root        string // path from this page back to output_dir: "", "../", ...
	Title       string
	ThemeAttr   string // "" follows the reader's system
	LinksNewTab bool
	Version     string
	Atom        string // the page's Atom feed, or ""
	Nav         []navLink
	Items       []itemView
}

func (r *Renderer) renderRiver(ctx context.Context, out *firehose.Output, nav []navLink, meta map[int64]feedMeta) error {
	now := r.Now()
	items, err := r.items.FindItems(ctx, out.Filter(now.Add(-r.cfg.MaxDisplayWindow())))
	if err != nil {
		return err
	}
	items = r.inWindow(now, out, items, meta)
	if err := r.writeAtom(out, items, meta); err != nil {
		return err
	}

	var alsoVia map[*firehose.Item][]string
	if r.cfg.Settings.Dedupe {
		items, alsoVia = dedupeItems(items, meta, r.feedOrder(meta))
	}
	items = r.limitPerFeed(items, meta)

	pv := pageView{
		ThemeAttr:   r.themeAttr(),
		LinksNewTab: r.cfg.Settings.LinksNewTab,
		Version:     firehose.Version,
		SiteTitle:   siteTitle,
		Title:       outputTitle(out),
		Items:       make([]itemView, 0, len(items)),
	}
	pv.Nav = make([]navLink, len(nav))
	copy(pv.Nav, nav)
	pv.Root = strings.Repeat("../", strings.Count(filepath.ToSlash(filepath.Join(".", out.File)), "/"))
	if f := out.AtomFile(); f != "" {
		pv.Atom = pv.Root + filepath.ToSlash(f)
	}
	for i := range pv.Nav {
		pv.Nav[i].Current = pv.Nav[i].File == out.File
		pv.Nav[i].File = pv.Root + strings.TrimPrefix(pv.Nav[i].File, "/")
	}

	isAll, day := out.IsAll(), ""
	for _, it := range items {
		v := r.itemView(it, out, meta[it.FeedID], isAll)
		v.AlsoVia, v.AlsoAll = shortList(alsoVia[it])
		if d := it.Published.In(r.cfg.Location).Format(dayDisplay); d != day {
			day, v.Day = d, d
		}
		pv.Items = append(pv.Items, v)
	}

	var buf bytes.Buffer
	if err := r.river.Execute(&buf, pv); err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: %s: %v", out.File, err)
	}
	return atomicWrite(filepath.Join(r.cfg.Settings.OutputDir, out.File), buf.Bytes())
}

// shortList joins names, up to two. Of more, it names one, and returns all of them too.
func shortList(names []string) (short, all string) {
	all = strings.Join(names, ", ")
	if len(names) <= 2 {
		return all, ""
	}
	return fmt.Sprintf("%s and %d more", names[0], len(names)-1), all
}

// itemView prepares an item for the page.
func (r *Renderer) itemView(it *firehose.Item, out *firehose.Output, fm feedMeta, isAll bool) itemView {
	s := r.cfg.Settings
	scope := firehose.ResolveBody(s.Body, out.Body, fm.conf.Body)
	img := firehose.ResolveExcerptImage(s.ExcerptImage, out.ExcerptImage, fm.conf.ExcerptImage)

	v := itemView{
		ID:       anchorID(fm.conf.URL, it),
		Title:    it.Title,
		URL:      it.URL,
		HasLink:  it.HasLink(),
		Datetime: it.Published.In(r.cfg.Location).Format(time.RFC3339),
		Display:  it.Published.In(r.cfg.Location).Format("15:04"), // under the day's heading
		FullTime: it.Published.In(r.cfg.Location).Format(timeDisplay),
		Source:   fm.title,
		Author:   it.Author,
	}
	if v.Title == "" {
		v.Title = "(untitled)"
	}
	if isAll && len(it.Categories) > 0 {
		v.Section = it.Categories[0]
	}
	if readingTimeOn(s.ReadingTime, out.ReadingTime) && it.WordCount > 0 {
		v.ReadMins = int(it.ReadingTime().Minutes())
	}
	if s.NoteTemplate != "" && it.URL != "" {
		v.NoteURL = template.URL(noteURL(s.NoteTemplate, it.Title, it.URL))
	}

	switch scope {
	case firehose.BodyTitle:
	case firehose.BodyFull:
		v.BodyHTML = template.HTML(it.BodyHTML)
	case firehose.BodyExcerptExpand:
		v.BodyHTML = template.HTML(excerpt(it, s.ExcerptWords, img))
		if it.FullContent {
			v.Expand = true
			v.FullHTML = template.HTML(it.BodyHTML)
		}
		// A teaser has nothing more to expand.
	default: // BodyExcerpt
		v.BodyHTML = template.HTML(excerpt(it, s.ExcerptWords, img))
		v.Teaser = v.HasLink && leadImageHTML(it, img) == ""
	}
	return v
}

func readingTimeOn(global bool, override *bool) bool {
	if override != nil {
		return *override
	}
	return global
}

// noteURL fills in {title} and {url} in the note template, and drops {quote}.
func noteURL(tmpl, title, itemURL string) string {
	repl := strings.NewReplacer(
		"{title}", url.QueryEscape(title),
		"{url}", url.QueryEscape(itemURL),
		"{quote}", "",
	)
	return repl.Replace(tmpl)
}

// anchorID is the item's id on the page, which the "you were here" marker relies
// on. It comes from the feed's URL and the item's GUID, so that it survives a
// rebuilt cache and one story from two feeds gets two ids.
func anchorID(feedURL string, it *firehose.Item) string {
	basis := it.GUID
	if basis == "" {
		basis = it.URL
	}
	if basis == "" {
		return it.ID.String()
	}
	sum := sha256.Sum256([]byte(feedURL + "|" + basis))
	return hex.EncodeToString(sum[:6])
}

// inWindow drops the items that are too old for their feed's window on this page.
func (r *Renderer) inWindow(now time.Time, out *firehose.Output, items []*firehose.Item, meta map[int64]feedMeta) []*firehose.Item {
	kept := items[:0]
	for _, it := range items {
		if !it.Published.Before(now.Add(-r.cfg.WindowOn(out, meta[it.FeedID].conf))) {
			kept = append(kept, it)
		}
	}
	return kept
}

// limitPerFeed keeps each feed's newest stories, up to its max_items. It runs
// after merging, so a story credited to another feed doesn't count.
func (r *Renderer) limitPerFeed(items []*firehose.Item, meta map[int64]feedMeta) []*firehose.Item {
	seen := map[int64]int{}
	kept := items[:0]
	for _, it := range items {
		seen[it.FeedID]++
		if limit := r.cfg.MaxItemsFor(meta[it.FeedID].conf); limit == 0 || seen[it.FeedID] <= limit {
			kept = append(kept, it)
		}
	}
	return kept
}

// feedOrder maps each feed's ID to its place in the config. When duplicates tie,
// the earlier feed wins.
func (r *Renderer) feedOrder(meta map[int64]feedMeta) map[int64]int {
	byURL := map[string]int{}
	for i, fc := range r.cfg.Feeds {
		byURL[fc.URL] = i
	}
	order := map[int64]int{}
	for id, fm := range meta {
		order[id] = byURL[fm.conf.URL]
	}
	return order
}
