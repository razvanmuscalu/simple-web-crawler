// Package crawl2 is a mock of the stage-one design in docs/scaled_design.md §1: the crawl of
// internal/crawl with the wave barrier removed. A fixed pool of long-lived workers shares one
// frontier, so a page is fetched as soon as it is claimed rather than when its depth completes.
//
// It is a demonstration and is not wired into the shipped program. The barrier is what made the
// output of requirements.md §5 possible, so that output does not survive: pages are reported as
// they land, in arrival order, rather than sorted and grouped by depth.
package crawl2

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/alitto/pond/v2"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
	"github.com/razvanmuscalu/simple-web-crawler/internal/fetch"
	"github.com/razvanmuscalu/simple-web-crawler/internal/link"
)

// Config bounds a crawl. MaxDepth and MaxPages are unlimited when negative; depth 0 is the
// start page, so a MaxDepth of 0 crawls it alone.
type Config struct {
	Concurrency int
	MaxDepth    int
	MaxPages    int
}

// Crawler walks one subdomain. A Crawler is reusable but not safe for concurrent calls to
// Crawl, which resets the visited set.
type Crawler struct {
	fetcher  fetch.Fetcher
	reporter crawl.Reporter
	cfg      Config

	root *url.URL

	mu      sync.Mutex
	visited map[string]struct{}
	claimed int

	reportMu sync.Mutex
}

// New returns a Crawler fetching with fetcher, reporting to reporter, bounded by cfg.
func New(fetcher fetch.Fetcher, reporter crawl.Reporter, cfg Config) *Crawler {
	return &Crawler{fetcher: fetcher, reporter: reporter, cfg: cfg}
}

// Crawl visits every page reachable from start on start's own host, reporting each page as it
// lands. A page that cannot be fetched is reported with its error and does not stop the crawl;
// only a start URL that is unparseable or not http(s) returns an error.
func (c *Crawler) Crawl(ctx context.Context, start string) error {
	root, err := url.Parse(strings.TrimSpace(start))
	if err != nil {
		return fmt.Errorf("start url %q: %w", start, err)
	}

	normalised, ok := link.Normalise(root, start)
	if !ok {
		return fmt.Errorf("start url %q is not http or https", start)
	}

	c.root = root
	c.visited = map[string]struct{}{normalised: {}}
	c.claimed = 1

	// pond's queue is unbounded by default, so Submit never blocks. That is what lets a worker
	// enqueue its own successors: the pool bounds execution rather than submission, so a
	// submitting worker holds nothing its children need to free — which is the deadlock
	// architecture.md §4 attributes to recursive fan-out under errgroup.SetLimit.
	//
	// Panic recovery is off so that a panic crashes the program, as it already does under
	// crawl's errgroup. Recovered, it would become a task error instead, and the first task
	// error cancels the group — abandoning every queued page while Wait still returns nil.
	pool := pond.NewPool(c.cfg.Concurrency, pond.WithoutPanicRecovery())
	defer pool.StopAndWait()

	// The group counts work in flight: Submit registers a task before queueing it and the task
	// deregisters on return, so the count cannot reach zero while a running page still has
	// successors to enqueue. Wait is therefore the "queue empty and every worker idle" predicate
	// that ends the crawl, maintained by pond rather than by this package.
	group := pool.NewGroup()

	var visit func(u string, depth int)
	visit = func(u string, depth int) {
		group.Submit(func() {
			page := c.fetchPage(ctx, u)
			c.report(depth, page)

			for _, next := range c.claim(page, depth) {
				visit(next, depth+1)
			}
		})
	}

	visit(normalised, 0)

	return group.Wait()
}

func (c *Crawler) withinDepth(depth int) bool {
	return c.cfg.MaxDepth < 0 || depth <= c.cfg.MaxDepth
}

func (c *Crawler) fetchPage(ctx context.Context, u string) crawl.Page {
	html, finalURL, err := c.fetcher.Fetch(ctx, u)
	if err != nil {
		return crawl.Page{URL: u, Err: err}
	}

	final, err := url.Parse(finalURL)
	if err != nil {
		return crawl.Page{URL: u, Err: fmt.Errorf("final url %q: %w", finalURL, err)}
	}

	normalised, ok := link.Normalise(final, finalURL)
	if !ok {
		return crawl.Page{URL: u, Err: fmt.Errorf("final url %q is not http or https", finalURL)}
	}

	page := crawl.Page{URL: u}
	if normalised != u {
		page.RedirectURL = normalised
	}
	if !link.SameHost(final, c.root) {
		return page
	}

	page.Links, err = link.Extract(final, strings.NewReader(html))
	if err != nil {
		return crawl.Page{URL: u, Err: err}
	}

	return page
}

func (c *Crawler) report(depth int, page crawl.Page) {
	c.reportMu.Lock()
	defer c.reportMu.Unlock()

	c.reporter.Report(depth, []crawl.Page{page})
}

// claim marks what page reached and returns the links this call is responsible for fetching.
// Marking the redirect target and claiming the links under one lock is what keeps a URL that
// one page redirects to and another links to down to a single fetch; with no wave boundary,
// which of the two gets there first is no longer decided in advance.
func (c *Crawler) claim(page crawl.Page, depth int) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	if page.RedirectURL != "" {
		c.visited[page.RedirectURL] = struct{}{}
	}
	if !c.withinDepth(depth + 1) {
		return nil
	}

	var unseen []string

	for _, raw := range page.Links {
		if c.cfg.MaxPages >= 0 && c.claimed >= c.cfg.MaxPages {
			break
		}

		if _, seen := c.visited[raw]; seen {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || !link.SameHost(u, c.root) {
			continue
		}

		c.visited[raw] = struct{}{}
		c.claimed++
		unseen = append(unseen, raw)
	}

	return unseen
}
