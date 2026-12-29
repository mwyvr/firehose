package feed

import (
	"bytes"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"golang.org/x/net/html"

	"github.com/mwyvr/firehose/htmlx"
	"golang.org/x/net/html/atom"
)

// highlightFormatter writes classes, not colours, so the stylesheet can offer light
// and dark.
var highlightFormatter = chromahtml.New(chromahtml.WithClasses(true))

// highlightBudget limits the time spent highlighting one feed document. Some
// lexers slow down quadratically on some input.
const highlightBudget = 5 * time.Second

// highlightMax is the longest code to highlight, in bytes. The budget can't stop a
// lexer partway, and some take seconds over a megabyte.
const highlightMax = 100 << 10

// highlight colours code blocks that declare their language. It subtracts the time
// it takes from budget; once that is spent, code stays plain.
func highlight(fragment string, budget *time.Duration) string {
	if !strings.Contains(fragment, "language-") && !strings.Contains(fragment, "lang-") {
		return fragment
	}
	nodes, err := parseFragment(fragment)
	if err != nil {
		return fragment
	}
	var buf bytes.Buffer
	for _, n := range nodes {
		// The code block may be the whole fragment, with no parent to visit it from.
		if n.Type == html.ElementNode && n.DataAtom == atom.Pre {
			if repl := highlightPre(n, budget); repl != nil {
				for _, r := range repl {
					if err := html.Render(&buf, r); err != nil {
						return fragment
					}
				}
				continue
			}
			if err := html.Render(&buf, n); err != nil {
				return fragment
			}
			continue
		}
		highlightTree(n, budget)
		if err := html.Render(&buf, n); err != nil {
			return fragment
		}
	}
	return htmlx.Rewrite(buf.String())
}

func highlightTree(n *html.Node, budget *time.Duration) {
	var next *html.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if c.Type == html.ElementNode && c.DataAtom == atom.Pre {
			if repl := highlightPre(c, budget); repl != nil {
				for _, r := range repl {
					n.InsertBefore(r, c)
				}
				n.RemoveChild(c)
			}
			continue
		}
		highlightTree(c, budget)
	}
}

// highlightPre returns what to replace a <pre> with, or nil to leave it as it is.
func highlightPre(pre *html.Node, budget *time.Duration) []*html.Node {
	code := firstElementChild(pre)
	if code == nil || code.DataAtom != atom.Code {
		return nil
	}
	lang := declaredLanguage(code)
	if lang == "" {
		return nil
	}
	// Highlighting rebuilds the block from this one element, so anything else
	// in the <pre> would be lost: leave such a block plain.
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c != code && (c.Type != html.TextNode || strings.TrimSpace(c.Data) != "") {
			return nil
		}
	}
	if holdsLinkOrImage(code) {
		return nil // only the text would survive
	}
	lexer := lexers.Get(lang)
	if lexer == nil {
		return nil // an unknown language stays plain
	}

	src := strings.TrimRight(textOf(code), "\n")
	if *budget <= 0 || len(src) > highlightMax {
		return nil
	}
	start := time.Now()
	defer func() { *budget -= time.Since(start) }()
	timed := &timedLexer{Lexer: lexer, deadline: start.Add(*budget)}

	iterator, err := chroma.Coalesce(timed).Tokenise(nil, src)
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	// The style is required, but unused when writing classes.
	if err := highlightFormatter.Format(&out, styles.Fallback, iterator); err != nil || timed.expired {
		return nil
	}
	repl, err := parseFragment(out.String())
	if err != nil {
		return nil
	}
	return repl
}

// holdsLinkOrImage reports whether n contains an image, or a link with text; empty
// links are line anchors.
func holdsLinkOrImage(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Img || c.DataAtom == atom.A && strings.TrimSpace(textOf(c)) != "" || holdsLinkOrImage(c) {
			return true
		}
	}
	return false
}

// timedLexer ends its token stream at a deadline.
type timedLexer struct {
	chroma.Lexer
	deadline time.Time
	expired  bool
}

func (l *timedLexer) Tokenise(options *chroma.TokeniseOptions, text string) (chroma.Iterator, error) {
	next, err := l.Lexer.Tokenise(options, text)
	if err != nil {
		return nil, err
	}
	return func() chroma.Token {
		if l.expired = l.expired || time.Now().After(l.deadline); l.expired {
			return chroma.EOF
		}
		return next()
	}, nil
}

func declaredLanguage(code *html.Node) string {
	for _, a := range code.Attr {
		if a.Key != "class" {
			continue
		}
		if cls := languageToken(a.Val); cls != "" {
			cls = strings.TrimPrefix(cls, "language-")
			return strings.TrimPrefix(cls, "lang-")
		}
	}
	return ""
}

func firstElementChild(n *html.Node) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			return c
		}
	}
	return nil
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Br {
			b.WriteByte('\n')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
