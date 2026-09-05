// Package crawl walks a subdomain breadth-first, one depth level at a time.
package crawl

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/razvanmuscalu/simple-web-crawler/internal/fetch"
	"github.com/razvanmuscalu/simple-web-crawler/internal/link"
)

// Page is the result of visiting one URL. A fetch that failed is data to be reported, not
// control flow, so the error travels with the page. Err != nil implies Links == nil and an
// empty RedirectURL.
//
// URL is the URL taken from the frontier. RedirectURL is the URL that answered, empty unless
// a redirect made it differ; both are marked visited, so the target is never fetched again
// under its own name.
type Page struct {
	URL         string
	RedirectURL string
	Links       []string
	Err         error
}

// Reporter receives each depth level once it has completed, already sorted by URL.
type Reporter interface {
	Report(depth int, pages []Page)
}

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
	reporter Reporter
	cfg      Config

	root    *url.URL
	visited map[string]struct{}
	claimed int
}

// New returns a Crawler fetching with fetcher, reporting to reporter, bounded by cfg.
func New(fetcher fetch.Fetcher, reporter Reporter, cfg Config) *Crawler {
	return &Crawler{fetcher: fetcher, reporter: reporter, cfg: cfg}
}

// Crawl visits every page reachable from start on start's own host, reporting each depth
// level as it completes. A page that cannot be fetched is reported with its error and does
// not stop the crawl; only a start URL that is unparseable or not http(s) returns an error.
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

	frontier := []string{normalised}
	for depth := 0; len(frontier) > 0 && c.withinDepth(depth); depth++ {
		g := new(errgroup.Group)
		g.SetLimit(c.cfg.Concurrency)

		var mu sync.Mutex
		var wave []Page
		var next []string

		for _, u := range frontier {
			g.Go(func() error {
				p := c.fetchPage(ctx, u)

				mu.Lock()
				defer mu.Unlock()
				wave = append(wave, p)
				if p.RedirectURL != "" {
					c.visited[p.RedirectURL] = struct{}{}
				}
				next = append(next, c.claimUnseen(p.Links)...)
				return nil
			})
		}
		_ = g.Wait()

		slices.SortFunc(wave, func(a, b Page) int { return strings.Compare(a.URL, b.URL) })
		c.reporter.Report(depth, wave)
		frontier = next
	}

	return nil
}

func (c *Crawler) withinDepth(depth int) bool {
	return c.cfg.MaxDepth < 0 || depth <= c.cfg.MaxDepth
}

func (c *Crawler) fetchPage(ctx context.Context, u string) Page {
	html, finalURL, err := c.fetcher.Fetch(ctx, u)
	if err != nil {
		return Page{URL: u, Err: err}
	}

	final, err := url.Parse(finalURL)
	if err != nil {
		return Page{URL: u, Err: fmt.Errorf("final url %q: %w", finalURL, err)}
	}

	normalised, ok := link.Normalise(final, finalURL)
	if !ok {
		return Page{URL: u, Err: fmt.Errorf("final url %q is not http or https", finalURL)}
	}

	page := Page{URL: u}
	if normalised != u {
		page.RedirectURL = normalised
	}
	if !link.SameHost(final, c.root) {
		return page
	}

	page.Links, err = link.Extract(final, strings.NewReader(html))
	if err != nil {
		return Page{URL: u, Err: err}
	}

	return page
}

// claimUnseen returns the links this call is responsible for fetching, having marked them
// visited. Claiming at discovery rather than at visit time is what keeps a URL linked from
// several pages in one wave down to a single fetch. Callers hold the wave mutex.
func (c *Crawler) claimUnseen(links []string) []string {
	var unseen []string

	for _, raw := range links {
		if c.cfg.MaxPages >= 0 && c.claimed >= c.cfg.MaxPages {
			break
		}

		u, err := url.Parse(raw)
		if err != nil || !link.SameHost(u, c.root) {
			continue
		}
		if _, seen := c.visited[raw]; seen {
			continue
		}

		c.visited[raw] = struct{}{}
		c.claimed++
		unseen = append(unseen, raw)
	}

	return unseen
}
