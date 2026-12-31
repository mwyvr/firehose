package render

import (
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"

	"github.com/mwyvr/firehose"
)

// mergeSyndicated finds the copies of one story among the items kept so far, the keys
// of copies, and leaves only the one whose feed comes first in the config. Google News
// comes last, as its links are only redirects.
func mergeSyndicated(items []*firehose.Item, copies map[*firehose.Item][]*firehose.Item, meta map[int64]feedMeta, feedOrder map[int64]int) {
	byTitle := map[string][]*firehose.Item{}
	for _, it := range items { // not over the map, so that the result is stable
		if _, ok := copies[it]; !ok {
			continue
		}
		title, _ := splitPublisher(it)
		if title := strings.Join(wordsOf(title, 0), " "); title != "" {
			byTitle[title] = append(byTitle[title], it)
		}
	}
	for _, same := range byTitle {
		sort.SliceStable(same, func(i, j int) bool {
			if a, b := fromGoogleNews(same[i]), fromGoogleNews(same[j]); a != b {
				return b
			}
			return feedOrder[same[i].FeedID] < feedOrder[same[j].FeedID]
		})
		for len(same) > 1 {
			// Copies of a copy count, as they are found: story grows while it is read.
			story, rest := same[:1:1], slices.Clone(same[1:])
			for i := 0; i < len(story); i++ {
				rest = slices.DeleteFunc(rest, func(it *firehose.Item) bool {
					found := sameStory(story[i], it) || sameOnGoogleNews(story[i], it, meta)
					if found {
						story = append(story, it)
					}
					return found
				})
			}
			for _, it := range story[1:] {
				copies[story[0]] = append(append(copies[story[0]], it), copies[it]...)
				delete(copies, it)
			}
			same = rest
		}
	}
}

// sameStory reports whether two items with the same title are copies of one story. A
// title alone doesn't tell: every town has its "Council Highlights". Copies share their
// time to the second, or else begin alike.
func sameStory(a, b *firehose.Item) bool {
	// On the minute, it may be only a date. Undated, it is when we fetched them.
	if a.Published.Equal(b.Published) && a.Published.Second() != 0 && !a.Undated && !b.Undated {
		return true
	}
	return a.FeedID != b.FeedID && a.Published.Sub(b.Published).Abs() < repostedWithin && sameOpening(a, b)
}

// fromGoogleNews reports whether an item is from a Google News search, which links to
// other sites' stories through its own address.
func fromGoogleNews(it *firehose.Item) bool {
	u, err := url.Parse(it.URL)
	return err == nil && strings.EqualFold(u.Host, "news.google.com")
}

// splitPublisher takes off the publisher that Google News adds to a title.
func splitPublisher(it *firehose.Item) (title, publisher string) {
	if i := strings.LastIndex(it.Title, " - "); i > 0 && fromGoogleNews(it) {
		return it.Title[:i], it.Title[i+len(" - "):]
	}
	return it.Title, ""
}

// sameOnGoogleNews reports whether two items with the same title are copies of one
// story, at least one of them from Google News. Its copies have no text and their own
// time, so either the publisher must match or the title be too long for chance.
func sameOnGoogleNews(a, b *firehose.Item, meta map[int64]feedMeta) bool {
	if !fromGoogleNews(a) && !fromGoogleNews(b) || a.Published.Sub(b.Published).Abs() >= repostedWithin {
		return false
	}
	publisher := func(it *firehose.Item) []string {
		if fromGoogleNews(it) {
			_, p := splitPublisher(it)
			return wordsOf(p, 0)
		}
		return wordsOf(meta[it.FeedID].title, 0)
	}
	title, _ := splitPublisher(a)
	return len(wordsOf(title, 0)) >= distinctTitle || slices.Equal(publisher(a), publisher(b))
}

const (
	repostedWithin = 48 * time.Hour
	distinctTitle  = 6 // words

	openingWords  = 8 // that must match
	minOpening    = 5 // of a shorter text
	datelineWords = 6 // that one copy may have before them: "PRINCE GEORGE, B.C. -"
)

func sameOpening(a, b *firehose.Item) bool {
	title := wordsOf(a.Title, 0)
	for _, x := range []string{a.BodyHTML, a.SummaryHTML} {
		for _, y := range []string{b.BodyHTML, b.SummaryHTML} {
			x, y := wordsOf(htmlText(x), openingWords+datelineWords), wordsOf(htmlText(y), openingWords+datelineWords)
			n := min(openingWords, len(x), len(y))
			if n < minOpening {
				continue
			}
			for _, opening := range [][]string{x[:n], y[:n]} {
				// A text that only repeats a short title says no more than the title.
				if len(title) < openingWords && len(title) >= n && slices.Equal(opening, title[:n]) {
					continue
				}
				if startsWithin(x, opening) && startsWithin(y, opening) {
					return true
				}
			}
		}
	}
	return false
}

// startsWithin reports whether words has opening in it.
func startsWithin(words, opening []string) bool {
	for i := 0; i+len(opening) <= len(words); i++ {
		if slices.Equal(words[i:i+len(opening)], opening) {
			return true
		}
	}
	return false
}

// wordsOf returns the words of a text in lower case, without punctuation: the first
// limit, or all if it is 0.
func wordsOf(text string, limit int) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if limit > 0 && len(words) > limit {
		words = words[:limit]
	}
	return words
}

// htmlText returns the start of a fragment's text, enough for its opening.
func htmlText(fragment string) string {
	tok := html.NewTokenizer(strings.NewReader(fragment))
	var b strings.Builder
	for b.Len() < 400 {
		switch tok.Next() {
		case html.ErrorToken:
			return b.String()
		case html.TextToken:
			b.Write(tok.Text())
			b.WriteByte(' ')
		}
	}
	return b.String()
}
