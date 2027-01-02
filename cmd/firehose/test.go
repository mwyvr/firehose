package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/mwyvr/firehose"
	"github.com/mwyvr/firehose/feed"
)

// runTest fetches one feed and prints all it can learn, including the start of a
// body that isn't a feed, as that is often a block page. It works without a config.
func runTest(ctx context.Context, configPath string, args []string) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	ua := fs.String("ua", "", "override User-Agent for this probe")
	tz := fs.String("tz", "", "IANA timezone assumed for zoneless dates (default UTC)")
	var hdrs headerFlags
	fs.Var(&hdrs, "H", `extra header, "Key: Value" (repeatable)`)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: firehose test [-ua STRING] [-tz ZONE] [-H \"Key: Value\"] URL")
	}
	feedURL := fs.Arg(0)

	fetchCfg := firehose.DefaultFetchConfig()
	var fields *firehose.Fields
	if cfg, err := firehose.LoadConfig(configPath); err == nil {
		fetchCfg = cfg.Fetch
		fields = cfg.FeedConfByURL()[feedURL].Fields
	} else {
		fmt.Fprintf(os.Stderr, "note: config not loaded (%v); using built-in fetch defaults\n", err)
	}

	preq := feed.ProbeRequest{URL: feedURL, UserAgent: *ua, Headers: hdrs.m, Timezone: *tz, Fields: fields}
	effectiveUA := fetchCfg.UserAgent
	if *ua != "" {
		effectiveUA = *ua
	}
	fmt.Printf("GET %s\n", firehose.PublicURL(feedURL))
	fmt.Printf("    user-agent: %s\n", effectiveUA)
	for k, v := range hdrs.m {
		fmt.Printf("    %s: %s\n", k, v)
	}

	p, perr := feed.RunProbe(ctx, fetchCfg, preq)

	for _, hop := range p.Hops {
		fmt.Printf("    -> %d %s\n", hop.Status, hop.To)
	}
	if p.ChainPermanent {
		fmt.Println("    chain permanent: a real fetch would persist the final URL")
	}
	if p.Status != 0 {
		fmt.Printf("status: %d\n", p.Status)
		printIf("proto", p.Proto)
		printIf("content-type", p.ContentType)
		printIf("server", p.Server)
		printIf("etag", p.ETag)
		printIf("last-modified", p.LastModified)
		fmt.Printf("body: %d bytes\n", p.BodyBytes)
	}

	if perr != nil {
		if p.BodySnippet != "" {
			fmt.Printf("\nbody snippet:\n%s\n", p.BodySnippet)
		}
		fmt.Printf("\nFAIL (%s)\n", firehose.ErrorCode(perr))
		if p.Status == 403 {
			fmt.Println("hint: 403 with a browser working often means CDN bot-filtering;")
			fmt.Println("      the snippet above usually names it. UA and Accept headers matter.")
		}
		return perr
	}

	fmt.Printf("\nparsed: %s %s — %q — %d items\n", p.FeedType, p.FeedVersion, p.FeedTitle, p.ItemCount)
	if p.Asks != "" {
		fmt.Printf("asks for %s between fetches (see fetch_every)\n", p.Asks)
	}
	if p.ItemCount == 0 {
		fmt.Println("note: the feed has no entries at the moment")
	}
	if p.DatesRescued > 0 {
		fmt.Printf("dates: %d of %d items name no time zone (%s assumed)\n", p.DatesRescued, p.ItemCount, p.Timezone)
	}
	if p.DatesUnparsed > 0 {
		fmt.Printf("dates: %d of %d items have NO usable date — those are dated\n", p.DatesUnparsed, p.ItemCount)
		fmt.Println("       by when they were first fetched")
	}
	if p.First != nil {
		it := p.First
		fmt.Println("first item:")
		fmt.Printf("    title:     %s\n", it.Title)
		fmt.Printf("    link:      %s\n", it.Link)
		fmt.Printf("    guid:      %s\n", it.GUID)
		switch it.PublishedTier {
		case feed.DateFromFeed:
			fmt.Printf("    published: %s\n", it.Published)
		case feed.DateRescued:
			fmt.Printf("    published: %s (no time zone given, %s assumed)\n", it.Published, p.Timezone)
		default:
			fmt.Printf("    published: NO usable date, raw=%q\n", it.PublishedRaw)
		}
		if it.FullContent {
			fmt.Println("    content:   full (content:encoded present) — excerpt+expand eligible")
		} else {
			fmt.Println("    content:   teaser (description only)")
		}
		fmt.Printf("    sanitized: %d words", it.Words)
		if it.LeadImage != "" {
			fmt.Printf("; lead image: %s", it.LeadImage)
		}
		fmt.Println()
	}
	fmt.Println("\nok")
	return nil
}

// headerFlags collects repeatable -H "Key: Value" flags.
type headerFlags struct{ m map[string]string }

func (h *headerFlags) String() string { return fmt.Sprint(h.m) }

func (h *headerFlags) Set(v string) error {
	k, val, ok := strings.Cut(v, ":")
	if !ok {
		return fmt.Errorf("header %q: want \"Key: Value\"", v)
	}
	if h.m == nil {
		h.m = map[string]string{}
	}
	h.m[strings.TrimSpace(k)] = strings.TrimSpace(val)
	return nil
}

func printIf(k, v string) {
	if v != "" {
		fmt.Printf("%s: %s\n", k, v)
	}
}
