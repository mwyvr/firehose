package firehose

import (
	"encoding/xml"
	"slices"
)

// OPML is the feed list in the format feed readers exchange. Each section is a
// group; a feed in several sections is in each group.
type OPML struct {
	XMLName xml.Name `xml:"opml"`
	Version string   `xml:"version,attr"`
	Head    OPMLHead `xml:"head"`
	Body    OPMLBody `xml:"body"`
}

// OPMLHead holds the document's title.
type OPMLHead struct {
	Title string `xml:"title"`
}

// OPMLBody holds the groups, and the feeds outside any.
type OPMLBody struct {
	Outlines []Outline `xml:"outline"`
}

// Outline is a group, with Children, or a feed, with an XMLURL.
type Outline struct {
	Text     string    `xml:"text,attr"`
	Title    string    `xml:"title,attr,omitempty"`
	Type     string    `xml:"type,attr,omitempty"`
	XMLURL   string    `xml:"xmlUrl,attr,omitempty"`
	Children []Outline `xml:"outline,omitempty"`
}

// BuildOPML lists cfg's feeds by section, in page order, then those in no section.
// With a section name, it lists only that one.
func BuildOPML(cfg *Config, section string) *OPML {
	doc := &OPML{Version: "2.0", Head: OPMLHead{Title: "firehose feeds"}}
	grouped := map[string]bool{} // URLs of feeds in at least one group

	outputs := cfg.ToOutputs()
	// The ALL river is every feed, so naming it asks for the full list.
	if slices.ContainsFunc(outputs, func(o *Output) bool { return o.Name == section && !o.Health && o.IsAll() }) {
		section = ""
	}

	for _, out := range outputs {
		if out.Health || out.IsAll() {
			continue
		}
		if section != "" && out.Name != section {
			continue
		}
		group := Outline{Text: out.Title}
		if group.Text == "" {
			group.Text = out.Name
		}
		for _, fc := range cfg.Feeds {
			if !feedInOutput(fc, out) {
				continue
			}
			group.Children = append(group.Children, feedOutline(fc))
			grouped[fc.URL] = true
		}
		if len(group.Children) > 0 {
			doc.Body.Outlines = append(doc.Body.Outlines, group)
		}
	}

	// Feeds in no section.
	if section == "" {
		for _, fc := range cfg.Feeds {
			if !grouped[fc.URL] {
				doc.Body.Outlines = append(doc.Body.Outlines, feedOutline(fc))
			}
		}
	}
	return doc
}

func feedInOutput(fc FeedConf, out *Output) bool {
	for _, c := range fc.Categories {
		if ContainsCategory(out.Categories, c) {
			return true
		}
	}
	return false
}

// feedOutline hides URL credentials: OPML files get shared.
func feedOutline(fc FeedConf) Outline {
	addr := PublicURL(fc.URL)
	title := fc.Title
	if title == "" {
		title = addr
	}
	return Outline{Text: title, Title: title, Type: "rss", XMLURL: addr}
}
