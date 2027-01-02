package firehose

import (
	"regexp"
	"strings"
)

// Fields turns JSON that isn't a feed into one, by naming the fields that hold what an
// entry needs. Anything beyond that, such as calculations, is for a program that
// writes a feed.
type Fields struct {
	Items string       `toml:"items"` // where the list of entries is; empty if it is the whole document
	ID    FieldPattern `toml:"id"`
	Title FieldPattern `toml:"title"`
	Link  FieldPattern `toml:"link"`
	Date  FieldPattern `toml:"date"`
	Text  FieldPattern `toml:"text"`
}

// FieldPattern is a field's path, "roads.0.name", or a text with paths in it,
// "{roads.0.name} ({status})". Of several, the first that has all its fields is used.
type FieldPattern []string

// UnmarshalTOML takes a string or a list of them.
func (p *FieldPattern) UnmarshalTOML(v any) error {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	*p = nil
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return Errorf(EINVALID, "want a field's path or a list of them, got %v", e)
		}
		*p = append(*p, s)
	}
	return nil
}

// FieldPlace matches a path in a pattern.
var FieldPlace = regexp.MustCompile(`\{([^{}]+)\}`)

// validate checks what can be known without the document.
func (f *Fields) validate() *Error {
	for _, p := range []struct {
		name    string
		pattern FieldPattern
	}{{"id", f.ID}, {"title", f.Title}, {"link", f.Link}, {"date", f.Date}, {"text", f.Text}} {
		for _, s := range p.pattern {
			if strings.TrimSpace(s) == "" {
				return Errorf(EINVALID, "fields.%s is empty", p.name)
			}
			if strings.ContainsAny(FieldPlace.ReplaceAllString(s, ""), "{}") {
				return Errorf(EINVALID, "fields.%s %q: unmatched brace", p.name, s)
			}
		}
	}
	if len(f.Title) == 0 {
		return Errorf(EINVALID, "fields.title is required")
	}
	return nil
}
