package render

import (
	"bytes"
	"strings"
	"unicode"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/feed"
	"github.com/mwyvr/firehose/htmlx"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// excerpt shortens an item to words words, as HTML. Code blocks are left out: half
// a program is no use in a teaser. So are images, apart from the lead image when
// image asks for it.
//
// It cuts the parsed tree, never the HTML text, and sanitizes the result.
func excerpt(it *firehose.Item, words int, image firehose.ExcerptImage) string {
	src := it.SummaryHTML
	if !hasText(truncateWords(src, words)) {
		src = it.BodyHTML
	}
	if strings.TrimSpace(src) == "" {
		return leadImageHTML(it, image) // no text, but maybe an image
	}

	truncated := truncateWords(src, words)
	out := leadImageHTML(it, image) + feed.Clean(truncated)
	return out
}

// hasText reports whether a fragment has any text.
func hasText(fragment string) bool {
	tok := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tok.Next() {
		case html.ErrorToken:
			return false
		case html.TextToken:
			if len(bytes.TrimSpace(tok.Text())) > 0 {
				return true
			}
		}
	}
}

// leadImageHTML returns the item's lead image if image asks for it, else "".
func leadImageHTML(it *firehose.Item, image firehose.ExcerptImage) string {
	if image != firehose.ExcerptImageLead || it.LeadImage == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<figure class="feeditem__leadimage"><img src="`)
	b.WriteString(html.EscapeString(it.LeadImage))
	b.WriteString(`" alt="" loading="lazy"></figure>`)
	return b.String()
}

// truncateWords keeps the first budget words of a fragment, without its images and
// code blocks, and marks the cut with an ellipsis.
func truncateWords(fragment string, budget int) string {
	ctxNode := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), ctxNode)
	if err != nil {
		// Cut it as plain text; the caller sanitizes the result.
		fields := strings.Fields(fragment)
		if len(fields) > budget {
			fields = fields[:budget]
			return strings.Join(fields, " ") + "\u2026"
		}
		return strings.Join(fields, " ")
	}

	total := 0
	for _, n := range nodes {
		total += proseWords(n)
	}

	remaining := budget
	var keep []*html.Node
	for _, n := range nodes {
		if remaining <= 0 {
			break
		}
		if kept := prune(n, &remaining); kept != nil {
			keep = append(keep, kept)
		}
	}

	// A cut between elements leaves no ellipsis behind; add it.
	if total > budget {
		for i := len(keep) - 1; i >= 0; i-- {
			if markCut(keep[i]) {
				break
			}
		}
	}

	var buf bytes.Buffer
	for _, n := range keep {
		if err := html.Render(&buf, n); err != nil {
			return fragment
		}
	}
	return htmlx.Rewrite(buf.String())
}

// proseWords counts the words under n that an excerpt could show.
func proseWords(n *html.Node) int {
	switch {
	case n.Type == html.TextNode:
		return len(strings.Fields(n.Data))
	case n.DataAtom == atom.Pre || n.DataAtom == atom.Img || n.DataAtom == atom.Figure:
		return 0
	}
	total := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		total += proseWords(c)
	}
	return total
}

// markCut adds an ellipsis to the last text under n and reports whether there was
// any.
func markCut(n *html.Node) bool {
	if n.Type == html.TextNode {
		text := strings.TrimRightFunc(n.Data, unicode.IsSpace)
		if text == "" {
			return false
		}
		if !strings.HasSuffix(text, "\u2026") {
			n.Data = text + "\u2026"
		}
		return true
	}
	for c := n.LastChild; c != nil; c = c.PrevSibling {
		if markCut(c) {
			return true
		}
	}
	return false
}

// truncateText cuts s after budget words and keeps its white space as it is. The
// space at the start may be all that separates it from a link before it.
func truncateText(s string, budget int) (out string, used int, cut bool) {
	count := 0
	inWord := false
	for i, r := range s {
		if unicode.IsSpace(r) {
			if inWord {
				inWord = false
				if count == budget && strings.TrimSpace(s[i:]) != "" {
					return s[:i] + "\u2026", budget, true
				}
			}
			continue
		}
		if !inWord {
			inWord = true
			count++
		}
	}
	return s, count, false
}

// hasContent reports whether n holds text, a line break or a rule.
func hasContent(n *html.Node) bool {
	if n.Type == html.TextNode {
		return strings.TrimSpace(n.Data) != ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Br || c.DataAtom == atom.Hr || hasContent(c) {
			return true
		}
	}
	return false
}

// prune cuts n down to the remaining words, changing it in place. It returns nil
// if nothing of n should stay.
func prune(n *html.Node, remaining *int) *html.Node {
	if *remaining <= 0 {
		return nil
	}
	switch n.Type {
	case html.TextNode:
		out, used, cut := truncateText(n.Data, *remaining)
		if !cut {
			*remaining -= used
			return n
		}
		n.Data = out
		*remaining = 0
		return n
	case html.ElementNode:
		switch n.DataAtom {
		case atom.Pre, atom.Img, atom.Figure:
			// Never cut a code block. The lead image is added separately.
			return nil
		}
	case html.CommentNode:
		return nil
	}

	var next *html.Node
	dropped := false
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if *remaining <= 0 || prune(c, remaining) == nil {
			n.RemoveChild(c)
			dropped = true
		}
	}
	if dropped && !hasContent(n) && n.DataAtom != atom.Td && n.DataAtom != atom.Th {
		return nil // it held only what was dropped
	}
	return n
}
