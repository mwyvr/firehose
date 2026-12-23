package main

import (
	"context"
	"strings"
	"testing"
)

// flag parsing stops at the subcommand, so a trailing -config would be ignored
// and the default config validated in its place.
func TestCheckRejectsTrailingArguments(t *testing.T) {
	err := run(context.Background(), []string{"check", "-config", "other.toml"})
	if err == nil || !strings.Contains(err.Error(), "check takes no arguments") {
		t.Errorf("got %v", err)
	}
}
