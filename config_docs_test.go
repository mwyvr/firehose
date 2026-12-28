package firehose

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// keys returns the option names of a config struct.
func keys(v any) []string {
	var out []string
	typ := reflect.TypeOf(v)
	for i := range typ.NumField() {
		if k := typ.Field(i).Tag.Get("toml"); k != "" && k != "-" {
			out = append(out, k)
		}
	}
	return out
}

// section cuts text from a line equal to heading to the next line that starts
// with stop.
func section(t *testing.T, text, heading, stop string) string {
	t.Helper()
	_, rest, ok := strings.Cut("\n"+text, "\n"+heading+"\n")
	if !ok {
		t.Fatalf("no %s", heading)
	}
	rest, _, _ = strings.Cut(rest, "\n"+stop)
	return rest
}

func TestInitShowsEveryOption(t *testing.T) {
	config := DefaultConfigTOML()
	_, feeds, _ := strings.Cut(config, "\n[[feed]]\n")
	feeds, _, _ = strings.Cut(feeds, "\n# [[feed]]\n")
	_, output, _ := strings.Cut(config, "\nname       = \"example\"")
	output, _, _ = strings.Cut(output, "\n[[feed]]\n")
	for heading, c := range map[string]struct {
		text string
		conf any
	}{
		"[settings]": {section(t, config, "[settings]", "["), Settings{}},
		"[fetch]":    {section(t, config, "[fetch]", "["), FetchConfig{}},
		"[fonts]":    {section(t, config, "[fonts]", "[["), FontConfig{}},
		"[[output]]": {"name = \n" + output, OutputConf{}},
		"[[feed]]":   {feeds, FeedConf{}},
	} {
		for _, k := range keys(c.conf) {
			if !regexp.MustCompile(`(?m)^(# )?` + k + `\s*=`).MatchString(c.text) {
				t.Errorf("firehose init does not show %s under %s", k, heading)
			}
		}
	}
}

// Whatever a reader uncomments must work.
func TestInitOptionsUncommented(t *testing.T) {
	text := regexp.MustCompile(`(?m)^# ([a-z_]+\s*=|\[\[feed\]\])`).ReplaceAllString(DefaultConfigTOML(), "$1")
	loadClean(t, text)
}

func TestConfigDocs(t *testing.T) {
	data, err := os.ReadFile("docs/config.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for heading, conf := range map[string]any{"## `[[feed]]`": FeedConf{}, "## `[[output]]`": OutputConf{}} {
		table := section(t, doc, heading, "## ")
		for _, k := range keys(conf) {
			if !strings.Contains(table, "\n| `"+k+"` ") {
				t.Errorf("docs/config.md does not describe %s under %s", k, heading)
			}
		}
	}
	loadClean(t, section(t, doc, "```toml", "```"))
}

func loadClean(t *testing.T, text string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("does not load: %v\n%s", err, text)
	}
	if len(cfg.Warnings) > 0 {
		t.Errorf("warnings: %v", cfg.Warnings)
	}
}
