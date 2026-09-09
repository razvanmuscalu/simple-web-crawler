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
	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl2"
	"github.com/razvanmuscalu/simple-web-crawler/internal/fetch"
	"github.com/razvanmuscalu/simple-web-crawler/internal/report"
)

const usage = "usage: crawler [flags] <start-url>"

type options struct {
	start       string
	concurrency int
	maxDepth    int
	maxPages    int
	timeout     time.Duration
	rate        float64
	robots      bool
}

// parse reads args. A nil options and a nil error mean args asked for help, which parse has
// already written to out.
func parse(args []string, out io.Writer) (*options, error) {
	fs := flag.NewFlagSet("crawler", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	concurrency := fs.Int("concurrency", 8, "maximum simultaneous in-flight requests")
	maxDepth := fs.Int("max-depth", -1, "maximum link depth from the start url; -1 is unlimited")
	maxPages := fs.Int("max-pages", -1, "maximum pages fetched; -1 is unlimited")
	timeout := fs.Duration("timeout", 10*time.Second, "per-request timeout")
	rateLimit := fs.Float64("rate", 5, "maximum requests per second; 0 is unlimited")
	robots := fs.Bool("robots", true, "obey the site's robots.txt")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(out)
			_, _ = io.WriteString(out, usage+"\n")
			fs.PrintDefaults()
			return nil, nil
		}
		return nil, err
	}

	if fs.NArg() != 1 {
		return nil, errors.New(usage)
	}
	if *concurrency < 1 {
		return nil, fmt.Errorf("--concurrency must be at least 1, got %d", *concurrency)
	}
	if *timeout <= 0 {
		return nil, fmt.Errorf("--timeout must be positive, got %s", *timeout)
	}
	if *rateLimit < 0 {
		return nil, fmt.Errorf("--rate must not be negative, got %v", *rateLimit)
	}

	return &options{
		start:       fs.Arg(0),
		concurrency: *concurrency,
		maxDepth:    *maxDepth,
		maxPages:    *maxPages,
		timeout:     *timeout,
		rate:        *rateLimit,
		robots:      *robots,
	}, nil
}

func (o *options) fetcher() *fetch.Client {
	return fetch.New(fetch.Config{
		Timeout: o.timeout,
		Rate:    o.rate,
		// A full set of in-flight requests should be able to leave together; it is the average
		// rate that is capped.
		Burst:  o.concurrency,
		Robots: o.robots,
	})
}

// Run crawls the start URL named in args, writing the report to out. It returns an error only
// for a usage problem — a missing, surplus or unusable start URL, or an invalid flag value.
// A page that cannot be fetched, the start page included, is reported rather than returned.
func Run(ctx context.Context, args []string, out io.Writer) error {
	opts, err := parse(args, out)
	if err != nil || opts == nil {
		return err
	}

	c := crawl.New(opts.fetcher(), report.New(out), crawl.Config{
		Concurrency: opts.concurrency,
		MaxDepth:    opts.maxDepth,
		MaxPages:    opts.maxPages,
	})

	return c.Crawl(ctx, opts.start)
}

// Run2 is Run driving internal/crawl2 instead: the mock of docs/scaled_design.md §1, where
// long-lived workers share a frontier and there is no wave barrier. It exists to be run and
// tested, is deliberately not wired into main, and its output is neither sorted nor grouped by
// depth — that is the barrier's doing, and the barrier is what the mock removes.
func Run2(ctx context.Context, args []string, out io.Writer) error {
	opts, err := parse(args, out)
	if err != nil || opts == nil {
		return err
	}

	c := crawl2.New(opts.fetcher(), report.New(out), crawl2.Config{
		Concurrency: opts.concurrency,
		MaxDepth:    opts.maxDepth,
		MaxPages:    opts.maxPages,
	})

	return c.Crawl(ctx, opts.start)
}
