package render

import (
	"context"
	"os"
	"testing"

	"github.com/mwyvr/firehose"
)

// Every file firehose writes on its own account must be refused as an output.
func TestOwnFilesAreReserved(t *testing.T) {
	cfg := testConfig(t)
	cfg.Outputs = nil
	if err := newRenderer(t, cfg, nil).RenderAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(cfg.Settings.OutputDir)
	if err != nil || len(files) == 0 {
		t.Fatalf("no files written (%v)", err)
	}
	accepts := func(file string) bool {
		c := *firehose.DefaultConfig()
		c.Settings.OutputDir, c.Settings.CacheDB = "/out", "/cache.db"
		c.Outputs = []firehose.OutputConf{{Name: "x", File: file}}
		return c.Validate() == nil
	}
	if !accepts("news.html") {
		t.Fatal("an ordinary output file must be accepted")
	}
	for _, f := range files {
		if accepts(f.Name()) {
			t.Errorf("%s accepted as an output file", f.Name())
		}
	}
}
