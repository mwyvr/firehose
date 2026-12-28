// Package htmlx writes void elements the HTML5 way, <br> rather than <br/>.
package htmlx

import "regexp"

var voidSelfClose = regexp.MustCompile(`<(area|base|br|col|embed|hr|img|input|link|meta|source|track|wbr)([^>]*?)/>`)

// Rewrite does so for the output of x/net/html.Render.
func Rewrite(serialized string) string {
	return voidSelfClose.ReplaceAllString(serialized, "<$1$2>")
}
