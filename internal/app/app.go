// Package app parses the command line and wires the crawler to its fetcher and reporter.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
	"github.com/razvanmuscalu/simple-web-crawler/internal/fetch"
	"github.com/razvanmuscalu/simple-web-crawler/internal/report"
)

const usage = "usage: crawler [flags] <start-url>"

// Run crawls the start URL named in args, writing the report to out. It returns an error only
// for a usage problem — a missing, surplus or unusable start URL, or an invalid flag value.
// A page that cannot be fetched, the start page included, is reported rather than returned.
func Run(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("crawler", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	concurrency := fs.Int("concurrency", 8, "maximum simultaneous in-flight requests")
	maxDepth := fs.Int("max-depth", -1, "maximum link depth from the start url; -1 is unlimited")
	maxPages := fs.Int("max-pages", -1, "maximum pages fetched; -1 is unlimited")
	timeout := fs.Duration("timeout", 10*time.Second, "per-request timeout")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(out)
			_, _ = io.WriteString(out, usage+"\n")
			fs.PrintDefaults()
			return nil
		}
		return err
	}

	if fs.NArg() != 1 {
		return errors.New(usage)
	}
	if *concurrency < 1 {
		return fmt.Errorf("--concurrency must be at least 1, got %d", *concurrency)
	}
	if *timeout <= 0 {
		return fmt.Errorf("--timeout must be positive, got %s", *timeout)
	}

	c := crawl.New(fetch.New(*timeout), report.New(out), crawl.Config{
		Concurrency: *concurrency,
		MaxDepth:    *maxDepth,
		MaxPages:    *maxPages,
	})

	return c.Crawl(ctx, fs.Arg(0))
}
