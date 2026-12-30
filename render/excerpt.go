package render

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	text := truncateWords(it.SummaryHTML, words)
	if text == "" {
		text = truncateWords(it.BodyHTML, words)
	}
	return leadImageHTML(it, image) + feed.Clean(text)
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
// code blocks, and marks the cut with an ellipsis. It returns "" if no text is left.
func truncateWords(fragment string, budget int) string {
	ctxNode := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), ctxNode)
	if err != nil {
		return truncatePlain(fragment, budget) // nested too deeply
	}

	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	total, remaining := proseWords(root), budget
	if prune(root, &remaining) == nil {
		return ""
	}
	if total > budget {
		markCut(root) // a cut between elements leaves no ellipsis behind
	}

	var buf bytes.Buffer
	for n := root.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&buf, n); err != nil {
			return fragment
		}
	}
	return htmlx.Rewrite(buf.String())
}

// truncatePlain is truncateWords for a fragment that doesn't parse. It keeps only the
// text: cutting the HTML could leave tags open around the rest of the page.
func truncatePlain(fragment string, budget int) string {
	var text strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(fragment))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			out, _, _ := truncateText(strings.Join(strings.Fields(text.String()), " "), budget)
			if out == "" {
				return ""
			}
			return "<p>" + html.EscapeString(out) + "</p>"
		case html.TextToken:
			text.Write(tokens.Text())
		default:
			text.WriteByte(' ')
		}
	}
}

// proseWords counts the words under n that an excerpt could show.
func proseWords(n *html.Node) int {
	switch {
	case n.Type == html.TextNode:
		_, words, _ := truncateText(n.Data, math.MaxInt)
		return words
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
// space at the start may be all that separates it from a link before it. Chinese
// and Japanese put no spaces between words, so there each character is one.
func truncateText(s string, budget int) (out string, used int, cut bool) {
	inWord := false
	for i, r := range s {
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if !inWord || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) {
			if used == budget {
				return strings.TrimRight(s[:i], "\u2026 \t\r\n\u00a0") + "\u2026", used, true
			}
			used++
		}
		inWord = true
	}
	return s, used, false
}

// inline are the kept elements that sit within a line of text.
var inline = map[atom.Atom]bool{
	atom.A: true, atom.Code: true, atom.Em: true, atom.Strong: true, atom.B: true,
	atom.I: true, atom.Sub: true, atom.Sup: true, atom.Del: true, atom.Mark: true,
}

// hasContent reports whether n holds text or, within a line, a line break.
func hasContent(n *html.Node) bool {
	return hasText(n) || inline[n.DataAtom] && holds(n, atom.Br)
}

func hasText(n *html.Node) bool {
	if n.Type == html.TextNode {
		return strings.TrimSpace(n.Data) != ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasText(c) {
			return true
		}
	}
	return false
}

// holds reports whether n is, or contains, one of the elements.
func holds(n *html.Node, elements ...atom.Atom) bool {
	if n.Type == html.ElementNode && slices.Contains(elements, n.DataAtom) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if holds(c, elements...) {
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
		n.Data = out
		*remaining -= used
		if cut {
			*remaining = 0
		}
		return n
	case html.ElementNode:
		switch n.DataAtom {
		case atom.Br, atom.Hr:
			return n
		case atom.Pre, atom.Img, atom.Figure:
			// Never cut a code block. The lead image is added separately.
			return nil
		}
	case html.CommentNode:
		return nil
	}

	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		apart := holds(c, atom.Img, atom.Pre, atom.Figure)
		if *remaining > 0 && prune(c, remaining) != nil {
			continue
		}
		if apart && *remaining > 0 && c.PrevSibling != nil && startsWord(next) {
			// It kept the words on either side apart.
			n.InsertBefore(&html.Node{Type: html.TextNode, Data: " "}, c)
		}
		n.RemoveChild(c)
	}
	// An emptied cell keeps the ones after it in their columns.
	if !hasContent(n) && n.DataAtom != atom.Td && n.DataAtom != atom.Th {
		return nil
	}
	return n
}

// startsWord reports whether n is an element or text that starts with a word.
func startsWord(n *html.Node) bool {
	if n == nil || n.Type != html.TextNode {
		return n != nil
	}
	r, _ := utf8.DecodeRuneInString(n.Data)
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
