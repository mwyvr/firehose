package feed

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/mwyvr/firehose/htmlx"
	"golang.org/x/net/html/atom"
)

// normalizeTypography applies firehose's "one voice" intent to text: straight
// quotes become curly, "--"/"---" become em dashes, "..." becomes an
// ellipsis. It operates on text nodes only and never descends into <pre> or
// <code> — the cross-cutting rule; curling a quote inside a program corrupts
// it. Toggleable via settings.typography.
func normalizeTypography(fragment string) string {
	if fragment == "" {
		return fragment
	}
	nodes, err := parseFragment(fragment)
	if err != nil {
		return fragment
	}
	var buf bytes.Buffer
	var prev rune // last character of the text so far, across inline elements
	for _, n := range nodes {
		normalizeNode(n, &prev)
		if err := html.Render(&buf, n); err != nil {
			return fragment
		}
	}
	return htmlx.Rewrite(buf.String())
}

// inlineElements do not interrupt a run of text.
var inlineElements = map[atom.Atom]bool{
	atom.A: true, atom.Em: true, atom.Strong: true, atom.B: true, atom.I: true,
	atom.Sub: true, atom.Sup: true, atom.Del: true, atom.Mark: true,
	atom.Code: true, atom.Span: true,
}

func normalizeNode(n *html.Node, prev *rune) {
	if n.Type == html.TextNode {
		n.Data = smartenAfter(*prev, n.Data)
		if r, size := utf8.DecodeLastRuneInString(n.Data); size > 0 {
			*prev = r
		}
		return
	}
	block := n.Type == html.ElementNode && !inlineElements[n.DataAtom]
	if block {
		*prev = 0
		defer func() { *prev = 0 }()
	}
	if n.Type == html.ElementNode && (n.DataAtom == atom.Pre || n.DataAtom == atom.Code) {
		// Never transform inside code, but a quote after it needs to know
		// what it follows.
		if r, size := utf8.DecodeLastRuneInString(textOf(n)); size > 0 {
			*prev = r
		}
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		normalizeNode(c, prev)
	}
}

// smartenAfter performs the character-level substitutions on a single text run.
// Quote direction: opening after start-of-run, whitespace, an opening
// bracket/dash, or an opening quote of the other kind; closing otherwise. An
// apostrophe between letters is always a right single quote.
// prev is the character the run follows, 0 at the start of a block.
func smartenAfter(prev rune, s string) string {
	s = strings.ReplaceAll(s, "...", "\u2026")
	s = strings.ReplaceAll(s, "---", "\u2014")
	s = strings.ReplaceAll(s, "--", "\u2014")

	if !strings.ContainsAny(s, `"'`) {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch r {
		case '"':
			r = '\u201d' // ”
			if opensQuote(prev, s[i+1:]) || prev == '\u2018' {
				r = '\u201c' // “
			}
		case '\'':
			r = '\u2019' // ’
			if opensQuote(prev, s[i+1:]) || prev == '\u201c' {
				r = '\u2018' // ‘
			}
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// opensQuote reports whether a quote between prev and next opens: at the start
// of a block, after whitespace or an opening bracket or dash, or between an
// ellipsis and a word.
func opensQuote(prev rune, next string) bool {
	if prev == '\u2026' {
		r, _ := utf8.DecodeRuneInString(next)
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	return prev == 0 || unicode.IsSpace(prev) || strings.ContainsRune("([{\u2014\u2013", prev)
}
