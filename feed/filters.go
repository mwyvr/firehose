package feed

import (
	"slices"
	"strings"
	"unicode"

	"github.com/mwyvr/firehose"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// skipByFilters reports whether the feed's filters drop a story. Any exclude drops
// it; if there are includes, one must match.
func skipByFilters(fd *firehose.Feed, title, bodyHTML, summaryHTML, link string) bool {
	hay := foldText(" " + title + " " + visibleText(bodyHTML) + " " + visibleText(summaryHTML))
	for _, kw := range fd.Exclude {
		if !blank(kw) && strings.Contains(hay, foldText(kw)) {
			return true
		}
	}
	l := strings.ToLower(link)
	for _, kw := range fd.ExcludeURL {
		if !blank(kw) && strings.Contains(l, strings.ToLower(kw)) {
			return true
		}
	}

	if !anyKeyword(fd.Include) && !anyKeyword(fd.IncludeURL) {
		return false
	}
	for _, kw := range fd.Include {
		if !blank(kw) && strings.Contains(hay, foldText(kw)) {
			return false
		}
	}
	if link != "" {
		for _, kw := range fd.IncludeURL {
			if !blank(kw) && strings.Contains(l, strings.ToLower(kw)) {
				return false
			}
		}
	}
	return true
}

// anyKeyword reports whether kws holds a keyword; blank ones are ignored.
func anyKeyword(kws []string) bool {
	return slices.ContainsFunc(kws, func(kw string) bool { return !blank(kw) })
}

func blank(kw string) bool { return strings.TrimSpace(kw) == "" }

// plainPunctuation undoes typography, so a keyword matches however it was typed.
var plainPunctuation = strings.NewReplacer(
	"\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`,
	"\u2026", "...", "---", "--", "\u2014", "--",
)

// foldText is the form text and keywords are compared in: lower case, plain
// punctuation, and each run of white space (no-break included) as one space.
// Leading and trailing space stays, so " ai " still asks for a whole word.
func foldText(s string) string {
	var b strings.Builder
	space := false
	for _, r := range plainPunctuation.Replace(strings.ToLower(s)) {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// visibleText is the text of a fragment as read: inline elements do not split
// it, everything else does.
func visibleText(fragment string) string {
	tok := html.NewTokenizer(strings.NewReader(fragment))
	var b strings.Builder
	for {
		switch tok.Next() {
		case html.ErrorToken:
			b.WriteByte(' ')
			return b.String()
		case html.TextToken:
			b.Write(tok.Text())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			if name, _ := tok.TagName(); !inlineElements[atom.Lookup(name)] {
				b.WriteByte(' ')
			}
		}
	}
}
