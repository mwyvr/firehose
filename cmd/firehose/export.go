package main

import (
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"

	"github.com/mwyvr/firehose"
)

// runExport writes the feed list as OPML to stdout. Document assembly is
// domain logic (firehose.BuildOPML); this is flags and encoding only.
func runExport(configPath string, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	section := fs.String("section", "", "export only this section (output name)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("export takes no arguments (got %q); for one section use -section NAME", fs.Args())
	}

	cfg, err := loadAndReport(configPath)
	if err != nil {
		return err
	}

	if *section != "" && !slices.ContainsFunc(cfg.Outputs, func(o firehose.OutputConf) bool { return o.Name == *section }) {
		return fmt.Errorf("export: no output named %q in the config", *section)
	}

	doc := firehose.BuildOPML(cfg, *section)
	enc := xml.NewEncoder(os.Stdout)
	enc.Indent("", "  ")
	if _, err := fmt.Print(xml.Header); err != nil {
		return err
	}
	if err := enc.Encode(doc); err != nil {
		return err
	}
	fmt.Println()
	return nil
}
