// Package fetch retrieves pages over HTTP, admitting only 2xx HTML responses. It also owns
// the politeness surface: robots.txt, a rate limit, retries with backoff, and the request
// headers that keep the crawler from being mistaken for a script.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/cenkalti/backoff/v5"
	"golang.org/x/time/rate"
)

// Fetcher retrieves a page. html is the response body, and finalURL is the URL that
// answered, after any redirects.
type Fetcher interface {
	Fetch(ctx context.Context, url string) (html string, finalURL string, err error)
}

// Errors reported for a page that yields no links. All are wrapped, so callers that need to
// branch can use errors.Is.
var (
	ErrBadStatus  = errors.New("unexpected status")
	ErrNotHTML    = errors.New("unexpected content type")
	ErrDisallowed = errors.New("disallowed by robots.txt")
)

// maxBodyBytes bounds the read of a single response. A larger body is truncated at this
// point rather than failing the page: the links already read are still worth reporting.
const maxBodyBytes = 8 << 20

// maxAttempts counts the first try, so a page is fetched at most this many times.
const maxAttempts = 3

const defaultBackoff = 250 * time.Millisecond

// Config bounds and paces a Client. Rate is requests per second, and 0 is unlimited; Burst is
// how many may leave together before the rate binds.
type Config struct {
	Timeout time.Duration
	Rate    float64
	Burst   int
	Robots  bool
}

// Client is the HTTP Fetcher. Redirects are followed by the standard library client.
type Client struct {
	client  *http.Client
	timeout time.Duration
	limiter *rate.Limiter
	robots  *robots
	backoff time.Duration
}

var _ Fetcher = (*Client)(nil)

// maxIdleConnsPerHost keeps the pool wide enough for any sane --concurrency. A crawl talks
// to one host, and net/http's default of 2 closes and re-dials every connection beyond that
// after each response, so every page but two pays a fresh handshake.
const maxIdleConnsPerHost = 64

// New returns a Client applying cfg.Timeout to each attempt, covering the read of the body as
// well as the response headers.
func New(cfg Config) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = maxIdleConnsPerHost

	client := &http.Client{Transport: transport}

	c := &Client{client: client, timeout: cfg.Timeout, backoff: defaultBackoff}
	if cfg.Rate > 0 {
		c.limiter = rate.NewLimiter(rate.Limit(cfg.Rate), max(1, cfg.Burst))
	}
	if cfg.Robots {
		c.robots = newRobots(client)
	}

	return c
}

// result carries the status alongside the body so the retry policy can read it directly. It
// is populated even when gate rejects the response, which is why no error type has to carry
// the status for callers inside this package.
type result struct {
	html     string
	finalURL string
	status   int
}

// Fetch GETs url and returns its body if the response is 2xx text/html.
func (c *Client) Fetch(ctx context.Context, url string) (string, string, error) {
	if err := c.robots.allowed(ctx, url); err != nil {
		return "", "", err
	}

	// Built once, outside the retry loop, so an unusable URL fails permanently without the
	// retry policy having to recognise it.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", err
	}
	setHeaders(req)

	strategy := backoff.NewExponentialBackOff()
	strategy.InitialInterval = c.backoff

	res, err := backoff.Retry(ctx,
		func() (result, error) { return c.attempt(ctx, req) },
		backoff.WithBackOff(strategy),
		backoff.WithMaxTries(maxAttempts),
	)
	if err != nil {
		return "", "", err
	}

	return res.html, res.finalURL, nil
}

func (c *Client) attempt(parent context.Context, req *http.Request) (result, error) {
	// Waiting on the caller's context rather than the attempt's keeps queuing time out of the
	// request's own budget.
	if c.limiter != nil {
		if err := c.limiter.Wait(parent); err != nil {
			return result{}, backoff.Permanent(err)
		}
	}

	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()

	res, err := c.do(req.WithContext(ctx))
	if err != nil && !retryable(parent, res.status, err) {
		return res, backoff.Permanent(err)
	}

	return res, err
}

func (c *Client) do(req *http.Request) (result, error) {
	resp, err := c.client.Do(req)
	if err != nil {
		return result{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	res := result{status: resp.StatusCode}
	if err := gate(resp); err != nil {
		return res, err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return res, err
	}

	res.html = string(body)
	res.finalURL = resp.Request.URL.String()

	return res, nil
}

// retryable reports whether another attempt could plausibly succeed. A status of 0 means the
// request never produced a response, which covers transport failures and the per-attempt
// timeout; anything the server actually answered is retried only when it says "later".
func retryable(ctx context.Context, status int, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if errors.Is(err, ErrNotHTML) {
		return false
	}

	return status == 0 || status == http.StatusTooManyRequests || status >= 500
}

func gate(resp *http.Response) error {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%w %d", ErrBadStatus, resp.StatusCode)
	}

	raw := resp.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil || mediaType != "text/html" {
		return fmt.Errorf("%w %q", ErrNotHTML, raw)
	}

	return nil
}
