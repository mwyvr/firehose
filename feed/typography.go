package feed

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/mwyvr/firehose/htmlx"
	"golang.org/x/net/html/atom"
)

// normalizeTypography turns straight quotes, dashes typed as "--", and "..." into
// proper ones. It leaves code alone.
func normalizeTypography(fragment string) string {
	if fragment == "" {
		return fragment
	}
	nodes, err := parseFragment(fragment)
	if err != nil {
		return fragment
	}
	var buf bytes.Buffer
	var before quoteState
	for _, n := range nodes {
		normalizeNode(n, &before)
		if err := html.Render(&buf, n); err != nil {
			return fragment
		}
	}
	return htmlx.Rewrite(buf.String())
}

// quoteState is what a quote's direction depends on: the text before it in its
// block, across inline elements.
type quoteState struct {
	prev           rune // the last character, or 0 at the start of a block
	double, single bool // inside a quotation of that kind
}

// inlineElements do not interrupt a run of text.
var inlineElements = map[atom.Atom]bool{
	atom.A: true, atom.Em: true, atom.Strong: true, atom.B: true, atom.I: true,
	atom.Sub: true, atom.Sup: true, atom.Del: true, atom.Mark: true,
	atom.Code: true, atom.Span: true,
}

func normalizeNode(n *html.Node, before *quoteState) {
	if n.Type == html.TextNode {
		n.Data = before.smarten(n.Data)
		return
	}
	if n.Type == html.ElementNode && n.DataAtom == atom.Img {
		// A quote after an image ends the open quotation, or starts one.
		before.prev = 0
		if before.double {
			before.prev = '\uFFFC' // stands for the image
		}
		return
	}
	block := n.Type == html.ElementNode && !inlineElements[n.DataAtom]
	if block {
		*before = quoteState{}
		defer func() { *before = quoteState{} }()
	}
	if n.Type == html.ElementNode && (n.DataAtom == atom.Pre || n.DataAtom == atom.Code) {
		// Never transform inside code, but a quote after it needs to know
		// what it follows.
		if r, size := utf8.DecodeLastRuneInString(textOf(n)); size > 0 {
			before.prev = r
		}
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		normalizeNode(c, before)
	}
}

// smarten does it for one run of text. An apostrophe between letters is always a
// right quote.
func (q *quoteState) smarten(s string) string {
	s = strings.ReplaceAll(s, "...", "\u2026")
	s = strings.ReplaceAll(s, "---", "\u2014")
	s = strings.ReplaceAll(s, "--", "\u2014")

	if !strings.ContainsAny(s, quotes) {
		if r, size := utf8.DecodeLastRuneInString(s); size > 0 {
			q.prev = r
		}
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		var next string
		if strings.ContainsRune(quotes, r) {
			next = s[i+utf8.RuneLen(r):]
		}
		switch r {
		case '"':
			r = '\u201d' // ”
			if q.opens(next, q.double) || q.prev == '\u2018' || q.prev == '-' && startsWord(next, q.double) {
				r = '\u201c' // “
			}
		case '\'':
			r = '\u2019' // ’
			if (q.opens(next, q.single) || q.prev == '\u201c') && !decade.MatchString(next) {
				r = '\u2018' // ‘
			}
		}
		switch r {
		case '\u201c', '\u201d':
			q.double = r == '\u201c'
		case '\u2018':
			q.single = true
		case '\u2019':
			if after, _ := utf8.DecodeRuneInString(next); !unicode.IsLetter(after) {
				q.single = false
			}
		}
		b.WriteRune(r)
		q.prev = r
	}
	return b.String()
}

const quotes = `"'` + "\u201c\u201d\u2018\u2019"

// decade matches the rest of '90s after its apostrophe.
var decade = regexp.MustCompile(`^[0-9]{2}s\b`)

// opens reports whether a quote before next opens: at the start of a block, after
// whitespace or an opening bracket, or before a word after a dash or ellipsis.
// inside tells whether a quotation of its kind is open.
func (q *quoteState) opens(next string, inside bool) bool {
	switch q.prev {
	case '\u2026', '\u2014', '\u2013':
		return startsWord(next, inside)
	}
	return q.prev == 0 || unicode.IsSpace(q.prev) || strings.ContainsRune("([{", q.prev)
}

// startsWord reports whether next goes on with a word. If it doesn't tell, as at a
// tag or another quote, it does unless a quotation is open.
func startsWord(next string, inside bool) bool {
	if next == "" {
		return !inside
	}
	r, _ := utf8.DecodeRuneInString(next)
	return unicode.IsLetter(r) || unicode.IsDigit(r) ||
		!inside && (unicode.Is(unicode.Sc, r) || strings.ContainsRune("([{"+quotes, r))
}
