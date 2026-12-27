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

// highlightFormatter emits class-based markup (no inline colors), so the
// stylesheet — which knows about light and dark mode — owns the palette.
var highlightFormatter = chromahtml.New(chromahtml.WithClasses(true))

// highlightBudget limits the time spent highlighting one feed document. Some
// lexers slow down quadratically on some input.
const highlightBudget = 5 * time.Second

// highlight applies syntax highlighting to code blocks that declare a
// language (class="language-x" / "lang-x"); undeclared code stays plain.
// Toggleable via settings.highlight. Time taken comes off budget; once that is
// spent, code stays plain.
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
		// A code block is commonly a fragment ROOT, not a descendant; handle
		// the root case explicitly (parents handle the descendant case).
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
			continue // never descend into pre
		}
		highlightTree(c, budget)
	}
}

// highlightPre returns replacement nodes for a <pre> whose code child
// declares a known language, or nil to leave the block untouched (plain).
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
	lexer := lexers.Get(lang)
	if lexer == nil {
		return nil // declared but unknown: stay plain, never guess
	}

	if *budget <= 0 {
		return nil
	}
	start := time.Now()
	defer func() { *budget -= time.Since(start) }()
	timed := &timedLexer{Lexer: lexer, deadline: start.Add(*budget)}

	src := strings.TrimRight(textOf(code), "\n")
	iterator, err := chroma.Coalesce(timed).Tokenise(nil, src)
	if err != nil {
		return nil
	}
	var out bytes.Buffer
	// Style argument is required by the API but unused with class output.
	if err := highlightFormatter.Format(&out, styles.Fallback, iterator); err != nil || timed.expired {
		return nil
	}
	repl, err := parseFragment(out.String())
	if err != nil {
		return nil
	}
	return repl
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
