package render

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mwyvr/firehose"
)

// The Atom feed of a page (RFC 4287).

type atomFeed struct {
	XMLName   xml.Name      `xml:"http://www.w3.org/2005/Atom feed"`
	Base      string        `xml:"xml:base,attr"` // so relative links lead where they do on the page
	ID        string        `xml:"id"`
	Title     string        `xml:"title"`
	Updated   string        `xml:"updated"`
	Links     []atomLink    `xml:"link"`
	Generator atomGenerator `xml:"generator"`
	Entries   []atomEntry   `xml:"entry"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomGenerator struct {
	URI     string `xml:"uri,attr"`
	Version string `xml:"version,attr"`
	Name    string `xml:",chardata"`
}

type atomEntry struct {
	ID        string     `xml:"id"`
	Title     string     `xml:"title"`
	Link      atomLink   `xml:"link"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
	Author    string     `xml:"author>name"`
	Source    atomSource `xml:"source"`
	Summary   *atomHTML  `xml:"summary"`
	Content   *atomHTML  `xml:"content"`
}

// atomSource credits the feed a story came from. It leaves out the feed's
// address, which may hold a secret.
type atomSource struct {
	ID    string `xml:"id"`
	Title string `xml:"title"`
}

type atomHTML struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

func newAtomHTML(body string) *atomHTML {
	if strings.TrimSpace(body) == "" {
		return nil
	}
	return &atomHTML{Type: "html", Body: body}
}

// writeAtom writes the page's Atom feed, if it has one. When nothing has changed
// it leaves the file alone, so the web server can answer "not modified".
func (r *Renderer) writeAtom(out *firehose.Output, items []*firehose.Item, meta map[int64]feedMeta) error {
	file := out.AtomFile()
	if file == "" {
		return nil
	}
	data, err := r.atom(out, items, meta)
	if err != nil {
		return firehose.Errorf(firehose.EINTERNAL, "render: %s: %v", file, err)
	}
	path := filepath.Join(r.cfg.Settings.OutputDir, file)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return atomicWrite(path, data)
}

// atom builds the page's Atom feed from items, newest first.
func (r *Renderer) atom(out *firehose.Output, items []*firehose.Item, meta map[int64]feedMeta) ([]byte, error) {
	base, err := url.Parse(strings.TrimSuffix(r.cfg.Settings.BaseURL, "/") + "/")
	if err != nil {
		return nil, err
	}
	address := func(file string) string {
		return base.ResolveReference(&url.URL{Path: filepath.ToSlash(filepath.Join(".", file))}).String()
	}
	page, self := address(out.File), address(out.AtomFile())

	// Leave feeds out before merging duplicates. Merging first could credit a story
	// to a feed that is left out, and lose it.
	items = slices.DeleteFunc(slices.Clone(items), func(it *firehose.Item) bool {
		return atomScope(out, meta[it.FeedID]) == firehose.AtomNone
	})
	if r.cfg.Settings.Dedupe {
		items, _ = dedupeItems(items, meta, r.feedOrder(meta))
	}
	items = r.limitPerFeed(items, meta)
	if out.AtomItems > 0 && len(items) > out.AtomItems {
		items = items[:out.AtomItems]
	}

	doc := atomFeed{
		Base:    page[:strings.LastIndex(page, "/")+1],
		ID:      self,
		Title:   siteTitle + " :: " + outputTitle(out),
		Updated: atomTime(time.Unix(0, 0)),
		Links: []atomLink{
			{Rel: "self", Type: "application/atom+xml", Href: self},
			{Rel: "alternate", Type: "text/html", Href: page},
		},
		Generator: atomGenerator{URI: "https://github.com/mwyvr/firehose", Version: firehose.Version, Name: "firehose"},
	}
	if len(items) > 0 {
		doc.Updated = atomTime(items[0].Published) // not the time now, or every run would change the file
	}
	for _, it := range items {
		doc.Entries = append(doc.Entries, r.atomEntry(it, out, meta[it.FeedID], page))
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", " ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func (r *Renderer) atomEntry(it *firehose.Item, out *firehose.Output, fm feedMeta, page string) atomEntry {
	s := r.cfg.Settings
	published := atomTime(it.Published)
	feedURL := firehose.PublicURL(fm.conf.URL) // without the password, so changing it keeps the IDs
	e := atomEntry{
		ID:        atomID(feedURL, cmp.Or(it.GUID, it.URL, it.ID.String())),
		Title:     cmp.Or(it.Title, "(untitled)"),
		Published: published,
		Updated:   published, // the cache keeps no edit time
		Source:    atomSource{ID: atomID(feedURL), Title: fm.title},
		Author:    cmp.Or(it.Author, fm.title, siteTitle),
		// Atom wants a link. A story without its own gets its place on the page.
		Link: atomLink{Rel: "alternate", Href: cmp.Or(escapeURL(it.URL), page+"#i-"+anchorID(fm.conf.URL, it))},
	}

	scope := atomScope(out, fm)
	if scope == firehose.AtomFull {
		e.Content = newAtomHTML(it.BodyHTML)
	}
	// A teaser is already whole in the content, so it gets no excerpt.
	if scope == firehose.AtomExcerpt || scope == firehose.AtomFull && it.FullContent {
		img := firehose.ResolveExcerptImage(s.ExcerptImage, out.ExcerptImage, fm.conf.ExcerptImage)
		e.Summary = newAtomHTML(excerpt(it, s.ExcerptWords, img))
	}
	return e
}

func atomScope(out *firehose.Output, fm feedMeta) firehose.AtomScope {
	return firehose.ResolveAtom("", out.Atom, fm.conf.Atom)
}

// escapeURL percent-encodes characters an address may not contain, such as spaces.
// Browsers forgive them; Atom does not. Existing escapes stay.
func escapeURL(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c <= ' ' || c >= 0x7f || strings.IndexByte("\"<>\\^`{|}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func atomTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// atomID makes a permanent ID by hashing parts into a version 8 UUID.
func atomID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "|")))
	h[6] = h[6]&0x0f | 0x80
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}
