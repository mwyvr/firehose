package firehose

import (
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// BodyScope is a rendering scope for item bodies, resolved three-tier
// (settings -> output -> feed).
type BodyScope string

const (
	BodyTitle         BodyScope = "title"          // headline only
	BodyExcerpt       BodyScope = "excerpt"        // excerpt + title-link
	BodyFull          BodyScope = "full"           // full feed body, always expanded
	BodyExcerptExpand BodyScope = "excerpt+expand" // excerpt + collapsed full body (<details>)
)

// ExcerptImage controls whether the lead image survives into an excerpt.
type ExcerptImage string

const (
	ExcerptImageLead ExcerptImage = "lead" // keep first image, lazy, capped height
	ExcerptImageNone ExcerptImage = "none" // drop images from the excerpt
)

// AtomScope is how much of each story a page's Atom feed carries, resolved
// three-tier like BodyScope.
type AtomScope string

const (
	AtomNone    AtomScope = "none"    // page: no feed; feed: left out of them
	AtomTitle   AtomScope = "title"   // headline only
	AtomExcerpt AtomScope = "excerpt" // excerpt
	AtomFull    AtomScope = "full"    // excerpt and full text
)

// Output is one rendered river page (a section, or the ALL river, or the
// unlinked health page). Sections are not a special HTML type — an Output is
// the same template rendered against a different ItemFilter. The only
// section-aware element on a page is the nav strip, which is data-driven from
// the set of Outputs.
type Output struct {
	Name  string // stable identifier ("gov", "all")
	File  string // output filename ("gov.html", "index.html")
	Title string // page <h1> ("Government & EM")

	// Categories selects which items appear. ["*"] (or empty) is the ALL river.
	Categories []string

	// Per-output overrides: these win over settings. A feed can override Body
	// and ExcerptImage in turn, but not ReadingTime.
	Body         BodyScope
	ExcerptImage ExcerptImage
	ReadingTime  *bool

	// Atom is resolved from settings already; a feed can still override it.
	Atom AtomScope

	// AtomItems is the most stories the Atom feed carries; 0 is no limit.
	AtomItems int

	// InNav controls whether this output appears in the cross-page nav strip.
	// The firehose.html health page sets this false — generated every run, but
	// unlinked to the "public" nav. There is no security in this scheme.
	InNav bool

	// Health marks the special firehose.html output, rendered from feed
	// health state rather than the item river.
	Health bool
}

// IsAll reports whether this output is the ALL river (empty or "*" categories).
func (o *Output) IsAll() bool {
	if len(o.Categories) == 0 {
		return true
	}
	return slices.Contains(o.Categories, "*")
}

// AtomFile is the page's Atom feed, relative to output_dir: its own name with
// the extension .xml. Empty when it has none.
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

// Filter builds the ItemFilter for this output given the display-window cutoff
// (items published before since are excluded).
func (o *Output) Filter(since time.Time) ItemFilter {
	f := ItemFilter{Since: since}
	if !o.IsAll() {
		f.Categories = o.Categories
	}
	return f
}
