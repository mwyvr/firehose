package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/feed"
	"github.com/mwyvr/firehose/render"
	"github.com/mwyvr/firehose/sqlite"
)

// findFeed returns the URL of the one configured feed that name picks out: its
// URL, or any part of its URL or title.
func findFeed(cfg *firehose.Config, name string) (string, error) {
	var found []string
	for _, fc := range cfg.Feeds {
		if fc.URL == name {
			return fc.URL, nil
		}
		text := strings.ToLower(firehose.PublicURL(fc.URL) + "\n" + fc.Title)
		if strings.Contains(text, strings.ToLower(name)) {
			found = append(found, fc.URL)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no feed in the config matches %q", firehose.PublicURL(name))
	case 1:
		return found[0], nil
	}
	for i, u := range found {
		found[i] = firehose.PublicURL(u)
	}
	return "", fmt.Errorf("%q matches %d feeds:\n  %s", name, len(found), strings.Join(found, "\n  "))
}

func runGenerate(ctx context.Context, configPath string, force bool, only string) (err error) {
	var outputDir string
	defer func() {
		if p := recover(); p != nil {
			msg := fmt.Sprintf("panic: %v", p)
			if outputDir != "" {
				if werr := render.WriteFallbackHealth(outputDir, msg, string(debug.Stack())); werr != nil {
					fmt.Fprintf(os.Stderr, "firehose: fallback health write failed: %v\n", werr)
				}
			}
			err = errors.New(msg)
		}
	}()

	cfg, err := loadAndReport(configPath)
	if err != nil {
		return err
	}
	outputDir = cfg.Settings.OutputDir
	if only != "" {
		if only, err = findFeed(cfg, only); err != nil {
			return err
		}
	}

	db := sqlite.NewDB(cfg.Settings.CacheDB, cfg.Location)
	if err := db.Open(ctx); err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()

	feeds := sqlite.NewFeedService(db)
	items := sqlite.NewItemService(db)

	if err := feeds.SyncFeeds(ctx, cfg.ToFeeds()); err != nil {
		return err
	}
	fetcher := feed.NewFetcher(cfg, feeds, items)
	fetcher.Log = os.Stderr
	fetcher.Force = force
	fetcher.Only = only
	if err := fetcher.Run(ctx); err != nil {
		return err
	}

	r, err := render.New(cfg, items, feeds)
	if err != nil {
		return err
	}
	if err := r.RenderAll(ctx); err != nil {
		return err
	}

	cutoff := time.Now().Add(-cfg.Settings.CacheRetention.D())
	if _, err := items.PurgeExpired(ctx, cutoff); err != nil {
		return err
	}
	return nil
}

// runCheck is the preflight validator: config + template dry-run against a
// synthetic fixture. Touches neither network nor cache. ExecStartPre= fodder.
