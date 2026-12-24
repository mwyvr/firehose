package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mwyvr/firehose"
)

// flag parsing stops at the subcommand, so a trailing -config would be ignored
// and the default config validated in its place.
func TestCommandsRejectTrailingArguments(t *testing.T) {
	for _, cmd := range []string{"check", "init", "version", "export"} {
		err := run(context.Background(), []string{cmd, "extra", "-config", "other.toml"})
		if err == nil || !strings.Contains(err.Error(), cmd+" takes no arguments") {
			t.Errorf("%s: got %v", cmd, err)
		}
	}
}

func TestExportRejectsUnknownSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(firehose.DefaultConfigTOML()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runExport(path, []string{"-section", "nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("got %v", err)
	}
	if err := runExport(path, []string{"-section", "example"}); err != nil {
		t.Errorf("known section: %v", err)
	}
}

func TestHelpIsNotAnError(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"export", "-h"}, {"test", "-h"}} {
		if err := run(context.Background(), args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}
