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
// Quote direction: opening after start-of-run, whitespace, or an opening
// bracket/dash; closing otherwise. An apostrophe between letters is always
// a right single quote.
// prev is the character the run follows, 0 at the start of a block.
func smartenAfter(prev rune, s string) string {
	s = strings.ReplaceAll(s, "...", "\u2026")
	s = strings.ReplaceAll(s, "---", "\u2014")
	s = strings.ReplaceAll(s, "--", "\u2014")

	if !strings.ContainsAny(s, `"'`) {
		return s
	}

	runes := []rune(s)
	start := 0
	if prev != 0 {
		runes, start = append([]rune{prev}, runes...), 1
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := start; i < len(runes); i++ {
		switch r := runes[i]; r {
		case '"':
			if opensQuote(runes, i) {
				b.WriteRune('\u201c') // “
			} else {
				b.WriteRune('\u201d') // ”
			}
		case '\'':
			switch {
			case i > 0 && isWordRune(runes[i-1]):
				b.WriteRune('\u2019') // apostrophe / closing ’
			case opensQuote(runes, i):
				b.WriteRune('\u2018') // ‘
			default:
				b.WriteRune('\u2019') // ’
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// opensQuote reports whether a quote at index i should be an opening quote:
// at the start of the run, or after whitespace or an opening context.
func opensQuote(runes []rune, i int) bool {
	if i == 0 {
		return true
	}
	prev := runes[i-1]
	if unicode.IsSpace(prev) {
		return true
	}
	switch prev {
	case '(', '[', '{', '\u2014', '\u2013', '\u2018', '\u201c':
		return true
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
