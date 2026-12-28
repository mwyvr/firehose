// Command firehose fetches feeds and writes them as static pages. It runs from a
// timer or cron and exits when done.
package main

import (
	_ "time/tzdata" // time zones, for hosts without tzdata

	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"

	"github.com/mwyvr/firehose"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "firehose: %v\n", err)
		os.Exit(1)
	}
}

// run picks the subcommand.
func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("firehose", flag.ContinueOnError)
	configPath := fs.String("config", "/etc/firehose/config.toml", "path to TOML config")
	force := fs.Bool("force", false, "generate: fetch every feed now, ignoring backoff and fetch_every; with a feed's URL, or part of its URL or title, only that feed")
	fs.Usage = func() {
		_, _ = fmt.Fprintf(fs.Output(), "firehose %s\n", firehose.Version)
		_, _ = fmt.Fprint(fs.Output(), `usage: firehose [flags] [command]

Fetches RSS/Atom feeds and writes static river-of-news HTML. With no command,
runs a full generate pass: fetch -> cache -> render (atomic writes). With
-force, every feed is attempted now, ignoring failure backoff and fetch_every;
-force FEED does so for one feed, named by part of its URL or title.

commands:
  check     validate config and dry-run templates (no network, no cache)
  export    write the feed list as OPML to stdout (-section NAME to filter)
  init      write an annotated default configuration to stdout
  test URL  fetch and diagnose one feed, verbose (no cache; config optional)
            flags: -ua STRING, -tz ZONE, -H "Key: Value" (repeatable)
  version   print the version

flags:
`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // -h is not an error
		}
		return err
	}

	if fs.NArg() > 0 {
		cmd := fs.Arg(0)
		if fs.NArg() > 1 && slices.Contains([]string{"init", "version", "check"}, cmd) {
			return fmt.Errorf("%s takes no arguments (got %q); flags go first: firehose -config FILE %s", cmd, fs.Args()[1:], cmd)
		}
		switch cmd {
		case "init":
			fmt.Print(firehose.DefaultConfigTOML())
			return nil
		case "version":
			fmt.Println(firehose.Version)
			return nil
		case "check":
			return runCheck(*configPath)
		case "export":
			return runExport(*configPath, fs.Args()[1:])
		case "test":
			return runTest(ctx, *configPath, fs.Args()[1:])
		default:
			if *force && fs.NArg() == 1 {
				return runGenerate(ctx, *configPath, true, cmd)
			}
			fs.Usage()
			return fmt.Errorf("unknown subcommand %q", cmd)
		}
	}
	return runGenerate(ctx, *configPath, *force, "")
}

// loadAndReport loads the config and prints its warnings.
func loadAndReport(configPath string) (*firehose.Config, error) {
	cfg, err := firehose.LoadConfig(configPath)
	if err != nil {
		return nil, err
	}
	for _, w := range cfg.Warnings {
		fmt.Fprintf(os.Stderr, "firehose: warning: %s\n", w)
	}
	return cfg, nil
}

// runGenerate is the default command: fetch, store, render, then purge old items.
//
// If it panics, it writes a failure notice to firehose.html and exits with an
// error. A panic over a single feed doesn't get this far; the fetcher records it
// and carries on.
