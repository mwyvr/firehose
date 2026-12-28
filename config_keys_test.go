package firehose

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUnusedKeys(t *testing.T) {
	base := "[[output]]\nname = \"all\"\nfile = \"index.html\"\n"
	feed := "[[feed]]\nurl = \"https://a.example/f\"\n"
	for _, tc := range []struct{ name, toml, want string }{
		{"limit on the wrong side: feed", base + feed + "atom_items = 10\n",
			"atom_items has no effect under [[feed]]; it goes under [settings] or [[output]] (to limit one feed's stories, use max_items)"},
		{"limit on the wrong side: page", base + "max_items = 10\n",
			"max_items has no effect under [[output]]; it goes under [settings] or [[feed]] (to limit the page's Atom feed, use atom_items)"},
		{"one place to go", base + "timeout = \"5s\"\n",
			"timeout has no effect under [[output]]; it goes under [fetch]"},
		{"before any section", "atom_items = 10\n" + base,
			"atom_items has no effect outside any section; it goes under [settings] or [[output]]"},
		{"misspelled", base + "titel = \"x\"\n", `unknown config key "output.titel"`},
		{"unknown section", base + "[sitings]\nbody = \"full\"\n", `unknown config key "sitings.body"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := warningsFor(t, tc.toml); !slices.Contains(got, tc.want) {
				t.Errorf("warnings = %q, want %q", got, tc.want)
			}
		})
	}
	twice := base + "[[feed]]\nurl = \"https://a.example/f\"\natom_items = 1\n[[feed]]\nurl = \"https://b.example/f\"\natom_items = 1\n"
	if got := warningsFor(t, twice); len(got) != 1 {
		t.Errorf("the same mistake on two feeds: %q, want one warning", got)
	}
}

func warningsFor(t *testing.T, text string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	text += "[settings]\noutput_dir = \"/out\"\ncache_db = \"/cache.db\"\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Warnings
}
