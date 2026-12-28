package firehose

import "strings"

// Categories compare without regard to case and display as written. "*" matches
// every category. All category matching goes through this file.

// ContainsCategory reports whether cats contains want, ignoring case.
func ContainsCategory(cats []string, want string) bool {
	for _, c := range cats {
		if strings.EqualFold(c, want) {
			return true
		}
	}
	return false
}

// CategoriesIntersect reports whether cats and want share a category, ignoring
// case. "*" in want matches everything.
func CategoriesIntersect(cats, want []string) bool {
	for _, w := range want {
		if w == "*" || ContainsCategory(cats, w) {
			return true
		}
	}
	return false
}
