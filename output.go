package firehose

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// BodyScope is how much of a story a page shows.
type BodyScope string

const (
	BodyTitle         BodyScope = "title"
	BodyExcerpt       BodyScope = "excerpt"
	BodyFull          BodyScope = "full"
	BodyExcerptExpand BodyScope = "excerpt+expand" // excerpt, with the full text behind "Read more"
)

// ExcerptImage is whether an excerpt shows the story's lead image.
type ExcerptImage string

const (
	ExcerptImageLead ExcerptImage = "lead"
	ExcerptImageNone ExcerptImage = "none"
)

// AtomScope is how much of a story an Atom feed carries.
type AtomScope string

const (
	AtomNone    AtomScope = "none" // for a page, no Atom feed; for a feed, left out of them
	AtomTitle   AtomScope = "title"
	AtomExcerpt AtomScope = "excerpt"
	AtomFull    AtomScope = "full" // excerpt and full text
)

// Output is one page: a section, the ALL river, or the health page.
type Output struct {
	Name  string
	File  string
	Title string // heading and menu entry

	// Categories selects the items shown. Empty or "*" shows all.
	Categories []string

	// These win over settings. A feed can override all but ReadingTime.
	Body         BodyScope
	ExcerptImage ExcerptImage
	ReadingTime  *bool

	// Atom is never empty: ToOutputs falls back to the one in settings.
	Atom AtomScope

	// AtomItems is the most stories the Atom feed carries; 0 is no limit.
	AtomItems int

	// DisplayWindow is how far back the page goes; 0 leaves it to the feeds.
	DisplayWindow time.Duration

	// InNav puts the page in the menu. The health page is left out, which hides it
	// from nobody who knows its name.
	InNav bool

	// Health marks the health page.
	Health bool
}

// IsAll reports whether the page shows every category.
func (o *Output) IsAll() bool {
	if len(o.Categories) == 0 {
		return true
	}
	return slices.Contains(o.Categories, "*")
}

// AtomFile is the page's Atom feed, relative to output_dir: the page's own name
// with the extension .xml. It is "" if the page has none.
func (o *Output) AtomFile() string {
	if o.Health || o.Atom == AtomNone || o.Atom == "" {
		return ""
	}
	return atomFile(o.File)
}

func atomFile(page string) string {
	page = filepath.Join(".", page)
	return strings.TrimSuffix(page, filepath.Ext(page)) + ".xml"
}

// Filter selects the page's items published at or after since.
func (o *Output) Filter(since time.Time) ItemFilter {
	f := ItemFilter{Since: since}
	if !o.IsAll() {
		f.Categories = o.Categories
	}
	return f
}
