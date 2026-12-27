package feed

import (
	"bytes"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/andybalholm/cascadia"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"

	"github.com/mwyvr/firehose/htmlx"
	"golang.org/x/net/html/atom"
)

// policy is the structural-only sanitization policy: the tool that strips
// hostile markup is the same tool that enforces firehose's one visual voice.
// Publisher styling (style attrs, classes, fonts, tracking pixels) does not
// survive; structure does.
var policy = buildPolicy()

// languageClass preserves declared-language classes on code elements so the
// highlight pass can act on them (declared-language-only; never guess).
var languageClass = regexp.MustCompile(`^(language|lang)-[a-zA-Z0-9#+.-]+$`)

func buildPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()

	// Structure only: paragraphs, quotes, code, lists, emphasis, figures,
	// minor headings (item titles are h2; content headings nest below).
	p.AllowElements(
		"p", "br", "hr", "blockquote",
		"pre", "code",
		"em", "strong", "b", "i", "sub", "sup", "del", "mark",
		"ul", "ol", "li", "dl", "dt", "dd",
		"figure", "figcaption",
		"h3", "h4", "h5", "h6",
		"table", "thead", "tbody", "tr", "th", "td",
	)

	p.AllowAttrs("href").OnElements("a")
	p.AllowAttrs("src", "alt", "loading", "width", "height").OnElements("img")
	p.AllowAttrs("class").Matching(languageClass).OnElements("code")

	p.AllowURLSchemes("http", "https")
	p.RequireNoFollowOnLinks(true)

	return p
}

// compileStrip compiles per-feed strip_selectors. An invalid selector is a
// config error (EINVALID at the feed level; also caught by `firehose check`
// via CheckConfig).
func compileStrip(selectors []string) ([]cascadia.SelectorGroup, error) {
	if len(selectors) == 0 {
		return nil, nil
	}
	groups := make([]cascadia.SelectorGroup, 0, len(selectors))
	for _, s := range selectors {
		g, err := cascadia.ParseGroup(s)
		if err != nil {
			return nil, err
		}
		groups = append(groups, g)
	}
	return groups, nil
}

// sanitize converts raw feed HTML into firehose's one clean voice and reports
// the word count of the result. One parse, then in order:
//
//  1. strip — remove per-feed cruft nodes (strip_selectors), pre-sanitize.
//  2. blocks — turn elements the policy drops, but which separate text, into
//     ones it keeps.
//  3. absolutize — resolve relative href/src against base (the item's link);
//     relative URLs would otherwise resolve against the firehose host and 404.
//     Images are marked loading="lazy" here.
//  4. sanitize — bluemonday structural policy on the rendered result.
//
// Code blocks pass through untouched apart from the allowed language-* class
// (the never-transform-inside-pre/code rule; nothing here rewrites text
// nodes).
func sanitize(raw, baseURL string, strip []cascadia.SelectorGroup) (clean string, words int) {
	if strings.TrimSpace(raw) == "" {
		return "", 0
	}

	nodes, err := parseFragment(raw)
	if err != nil {
		// Nested too deeply to parse. Its tags may not balance, which would
		// spoil the rest of the page, so keep only the text.
		return plainText(raw)
	}

	base, berr := url.Parse(baseURL)
	resolve := berr == nil && base.IsAbs()

	// Positional and sibling selectors need a parent. An element no selector
	// names gives the top level one without adding matches.
	root := &html.Node{Type: html.ElementNode, Data: "firehose-fragment"}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	stripNodes(root, strip)
	dropEmptyImages(root)
	keepBlocks(root)

	var buf bytes.Buffer
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		reduceCodeClasses(n)
		if resolve {
			absolutizeTree(n, base)
		}
		if err := html.Render(&buf, n); err != nil {
			return plainText(raw)
		}
	}

	clean = htmlx.Rewrite(policy.Sanitize(buf.String()))
	return clean, countWords(clean)
}

// textOnly keeps text alone, with spaces where tags were.
var textOnly = bluemonday.StrictPolicy().AddSpaceWhenStrippingTag(true)

func plainText(raw string) (clean string, words int) {
	text := strings.Join(strings.Fields(textOnly.Sanitize(raw)), " ")
	if text == "" {
		return "", 0
	}
	clean = "<p>" + text + "</p>"
	return clean, countWords(clean)
}

// containers are block elements the policy drops, keeping their content.
var containers = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Center: true,
	atom.Details: true, atom.Div: true, atom.Fieldset: true, atom.Footer: true,
	atom.Form: true, atom.Header: true, atom.Hgroup: true, atom.Main: true,
	atom.Nav: true, atom.Section: true, atom.Summary: true,
}

// blocks are the kept elements that already stand apart from their neighbors.
var blocks = map[atom.Atom]bool{
	atom.P: true, atom.Hr: true, atom.Blockquote: true, atom.Pre: true,
	atom.Ul: true, atom.Ol: true, atom.Dl: true, atom.Figure: true, atom.Table: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
}

// keepBlocks stops the text of dropped block elements from running together:
// h1 and h2 become h3, and text directly inside a container becomes a paragraph.
func keepBlocks(n *html.Node) {
	switch n.DataAtom {
	case atom.Pre, atom.P, atom.Figure:
		return // no paragraphs in these
	case atom.H1, atom.H2:
		n.Data, n.DataAtom = "h3", atom.H3
		return
	}
	alone := oneContent(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if containers[c.DataAtom] && !alone {
			wrapText(c)
		}
		keepBlocks(c)
	}
}

// oneContent reports whether n is a list item or table cell with one thing in
// it, which n already sets apart.
func oneContent(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Li, atom.Td, atom.Th, atom.Dd, atom.Dt, atom.Figcaption:
	default:
		return false
	}
	count := 0
	for c := n.FirstChild; c != nil && count < 2; c = c.NextSibling {
		if hasContent(c) {
			count++
		}
	}
	return count < 2
}

// wrapText puts each run of inline content directly inside n in a paragraph.
func wrapText(n *html.Node) {
	var run []*html.Node
	flush := func(before *html.Node) {
		if slices.ContainsFunc(run, hasContent) {
			p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
			n.InsertBefore(p, before)
			for _, c := range run {
				n.RemoveChild(c)
				p.AppendChild(c)
			}
		}
		run = nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if holdsBlock(c) {
			flush(c)
			continue
		}
		run = append(run, c)
	}
	flush(nil)
}

// holdsBlock reports whether n is, or contains, a block element.
func holdsBlock(n *html.Node) bool {
	if n.Type == html.ElementNode && (blocks[n.DataAtom] || containers[n.DataAtom]) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if holdsBlock(c) {
			return true
		}
	}
	return false
}

// hasContent reports whether the policy leaves anything of n to see.
func hasContent(n *html.Node) bool {
	switch {
	case n.Type == html.TextNode:
		return strings.TrimSpace(n.Data) != ""
	case n.Type != html.ElementNode:
		return false
	}
	switch n.DataAtom {
	case atom.Img:
		return true
	case atom.Script, atom.Style, atom.Iframe, atom.Object, atom.Noscript, atom.Noembed, atom.Noframes, atom.Template:
		return false
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasContent(c) {
			return true
		}
	}
	return false
}

// reduceCodeClasses cuts each code element's class list down to the language it
// declares. Highlighters add classes of their own ("hljs language-go"), and the
// policy judges the attribute as a whole, so it would drop the language too.
func reduceCodeClasses(n *html.Node) {
	if n.Type == html.ElementNode && n.DataAtom == atom.Code {
		for i := range n.Attr {
			if n.Attr[i].Key == "class" {
				n.Attr[i].Val = languageToken(n.Attr[i].Val)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		reduceCodeClasses(c)
	}
}

// languageToken returns the first declared-language class in a class list, or
// "" (which the policy drops) when there is none.
func languageToken(classes string) string {
	for class := range strings.FieldsSeq(classes) {
		if languageClass.MatchString(class) {
			return class
		}
	}
	return ""
}

// Clean re-sanitizes an HTML fragment with the structural policy. The render
// layer uses it after excerpt truncation (the truncate-then-sanitize rule).
func Clean(fragment string) string { return policy.Sanitize(fragment) }

func parseFragment(fragment string) ([]*html.Node, error) {
	ctxNode := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	return html.ParseFragment(strings.NewReader(fragment), ctxNode)
}

func matchesAny(n *html.Node, strip []cascadia.SelectorGroup) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, g := range strip {
		if g.Match(n) {
			return true
		}
	}
	return false
}

// stripNodes removes descendants matching any strip selector.
func stripNodes(n *html.Node, strip []cascadia.SelectorGroup) {
	if len(strip) == 0 {
		return
	}
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if matchesAny(c, strip) {
			n.RemoveChild(c)
			continue
		}
		stripNodes(c, strip)
	}
}

// dropEmptyImages removes trackers, declared no larger than 1x1, and images with
// a blank address, which would resolve to the page itself.
func dropEmptyImages(n *html.Node) {
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if c.Type == html.ElementNode && c.DataAtom == atom.Img &&
			(blankSrc(c) || tiny(c, "width") && tiny(c, "height")) {
			n.RemoveChild(c)
			continue
		}
		dropEmptyImages(c)
	}
}

func blankSrc(n *html.Node) bool {
	for _, a := range n.Attr {
		if a.Key == "src" {
			return strings.TrimSpace(a.Val) == ""
		}
	}
	return true
}

func tiny(n *html.Node, attr string) bool {
	for _, a := range n.Attr {
		if a.Key == attr {
			v := strings.TrimSpace(a.Val)
			return v == "0" || v == "1"
		}
	}
	return false
}

// absolutizeTree rewrites a[href] and img[src] to absolute URLs against base
// and sets loading="lazy" on images.
func absolutizeTree(n *html.Node, base *url.URL) {
	if n.Type == html.ElementNode {
		switch n.DataAtom {
		case atom.A:
			resolveAttr(n, "href", base)
		case atom.Img:
			resolveAttr(n, "src", base)
			setAttr(n, "loading", "lazy")
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		absolutizeTree(c, base)
	}
}

func resolveAttr(n *html.Node, name string, base *url.URL) {
	for i := range n.Attr {
		if n.Attr[i].Key != name {
			continue
		}
		// The policy drops an address with a space in it; browsers accept one.
		val := strings.ReplaceAll(strings.TrimSpace(n.Attr[i].Val), " ", "%20")
		ref, err := url.Parse(val)
		if err != nil {
			return
		}
		if ref.IsAbs() {
			n.Attr[i].Val = val
			return
		}
		n.Attr[i].Val = base.ResolveReference(ref).String()
		return
	}
}

func setAttr(n *html.Node, name, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == name {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: name, Val: val})
}

// textContent extracts the text of an HTML fragment.
func textContent(fragment string) string {
	if fragment == "" {
		return ""
	}
	tok := html.NewTokenizer(strings.NewReader(fragment))
	var b strings.Builder
	for {
		switch tok.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			b.Write(tok.Text())
			b.WriteByte(' ')
		}
	}
}

// countWords counts words in the text content of sanitized HTML.
func countWords(clean string) int {
	return len(strings.Fields(textContent(clean)))
}

// firstImgSrc returns the src of the first <img> in an HTML fragment, or "".
func firstImgSrc(fragment string) string {
	tok := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tok.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := tok.TagName()
			if string(name) != "img" || !hasAttr {
				continue
			}
			for {
				k, v, more := tok.TagAttr()
				if string(k) == "src" {
					return string(v)
				}
				if !more {
					break
				}
			}
		}
	}
}
