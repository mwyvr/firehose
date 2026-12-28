package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckCountsWarnings(t *testing.T) {
	const page = "[settings]\noutput_dir = \"/out\"\ncache_db = \"/cache.db\"\n[[output]]\nname = \"all\"\nfile = \"index.html\"\n"
	for extra, want := range map[string]string{
		"":                              "config OK: ",
		"max_items = 1\n":               "config OK, 1 warning: ",
		"max_items = 1\ntitel = \"\"\n": "config OK, 2 warnings: ",
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(page+extra), 0o600); err != nil {
			t.Fatal(err)
		}
		if out := captureStdout(t, func() error { return runCheck(path) }); !strings.HasPrefix(out, want) {
			t.Errorf("check says %q, want %q", out, want)
		}
	}
}
