package firehose

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// sections are the config's tables and the options each one takes.
var sections = []struct {
	name, heading string
	keys          []string
}{
	{"settings", "[settings]", tomlKeys[Settings]()},
	{"fetch", "[fetch]", tomlKeys[FetchConfig]()},
	{"fonts", "[fonts]", tomlKeys[FontConfig]()},
	{"output", "[[output]]", tomlKeys[OutputConf]()},
	{"feed", "[[feed]]", tomlKeys[FeedConf]()},
}

// mixedUp are the two limits that are easily taken for each other.
var mixedUp = map[string]string{
	"feed.atom_items":  "to limit one feed's stories, use max_items",
	"output.max_items": "to limit the page's Atom feed, use atom_items",
}

func tomlKeys[T any]() []string {
	var keys []string
	for f := range reflect.TypeFor[T]().Fields() {
		if k := f.Tag.Get("toml"); k != "" && k != "-" {
			keys = append(keys, k)
		}
	}
	return keys
}

// unusedKey says what is wrong with a key the config doesn't use: an option in
// the wrong section, or no option at all.
func unusedKey(key toml.Key) string {
	option, where := key[len(key)-1], "outside any section"
	var right []string
	for _, s := range sections {
		if len(key) == 2 && s.name == key[0] {
			where = "under " + s.heading
		}
		if slices.Contains(s.keys, option) {
			right = append(right, s.heading)
		}
	}
	if len(right) == 0 || len(key) > 2 || len(key) == 2 && where == "outside any section" {
		return fmt.Sprintf("unknown config key %q", key.String())
	}
	msg := fmt.Sprintf("%s has no effect %s; it goes under %s", option, where, strings.Join(right, " or "))
	if hint := mixedUp[key.String()]; hint != "" {
		msg += " (" + hint + ")"
	}
	return msg
}
