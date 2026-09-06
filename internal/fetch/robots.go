package fetch

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sync"

	"github.com/temoto/robotstxt"
)

// maxRobotsBytes bounds the read of a robots.txt. Google stops at 500 KiB; a file larger than
// that is not one we need to honour in full.
const maxRobotsBytes = 512 << 10

// robots answers whether a URL may be fetched, caching one parsed robots.txt per host.
type robots struct {
	client *http.Client

	mu     sync.Mutex
	byHost map[string]*robotstxt.RobotsData
}

func newRobots(client *http.Client) *robots {
	return &robots{client: client, byHost: make(map[string]*robotstxt.RobotsData)}
}

// allowed returns ErrDisallowed for a URL the site's robots.txt refuses, and nil for
// everything else — including for a nil receiver, which is how --robots=false is expressed.
func (r *robots) allowed(ctx context.Context, rawURL string) error {
	if r == nil {
		return nil
	}

	u, err := url.Parse(rawURL)
	if err != nil {
		return nil // Let the fetch itself report an unusable URL.
	}

	if r.load(ctx, u).TestAgent(u.EscapedPath(), userAgent) {
		return nil
	}

	return ErrDisallowed
}

// load holds the lock across the fetch, which serialises the first request to a host. Wave 0
// is a single page, so the start host is loaded before the crawl has any concurrency, and no
// other host appears unless a redirect leaves the subdomain.
func (r *robots) load(ctx context.Context, u *url.URL) *robotstxt.RobotsData {
	host := u.Scheme + "://" + u.Host

	r.mu.Lock()
	defer r.mu.Unlock()

	if data, ok := r.byHost[host]; ok {
		return data
	}

	data, err := r.fetch(ctx, host)
	if err != nil {
		// A robots.txt we could not reach must not stop the crawl; the pages themselves will
		// fail too if the host is genuinely down.
		data = allowAll
	}
	r.byHost[host] = data

	return data
}

func (r *robots) fetch(ctx context.Context, host string) (*robotstxt.RobotsData, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"/robots.txt", nil)
	if err != nil {
		return nil, err
	}
	setHeaders(req)

	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRobotsBytes))
	if err != nil {
		return nil, err
	}

	// FromStatusAndBytes carries the RFC 9309 status rules: 2xx parses, any 4xx means no
	// robots.txt exists and everything is allowed, and 5xx is a temporary full disallow.
	return robotstxt.FromStatusAndBytes(resp.StatusCode, body)
}

// An empty robots.txt is how the library spells "no restrictions"; parsing one cannot fail.
var allowAll, _ = robotstxt.FromString("")
