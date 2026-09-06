// Package fetch retrieves pages over HTTP, admitting only 2xx HTML responses.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"
)

// Fetcher retrieves a page. html is the response body, and finalURL is the URL that
// answered, after any redirects.
type Fetcher interface {
	Fetch(ctx context.Context, url string) (html string, finalURL string, err error)
}

// Errors reported for a response that arrived but carries no links. Both are wrapped, so
// callers that need to branch can use errors.Is.
var (
	ErrBadStatus = errors.New("unexpected status")
	ErrNotHTML   = errors.New("unexpected content type")
)

// maxBodyBytes bounds the read of a single response. A larger body is truncated at this
// point rather than failing the page: the links already read are still worth reporting.
const maxBodyBytes = 8 << 20

// Client is the HTTP Fetcher. Redirects are followed by the standard library client.
type Client struct {
	client  *http.Client
	timeout time.Duration
}

var _ Fetcher = (*Client)(nil)

// maxIdleConnsPerHost keeps the pool wide enough for any sane --concurrency. A crawl talks
// to one host, and net/http's default of 2 closes and re-dials every connection beyond that
// after each response, so every page but two pays a fresh handshake.
const maxIdleConnsPerHost = 64

// New returns a Client applying timeout to each request, covering the read of the body as
// well as the response headers.
func New(timeout time.Duration) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = maxIdleConnsPerHost

	return &Client{client: &http.Client{Transport: transport}, timeout: timeout}
}

// Fetch GETs url and returns its body if the response is 2xx text/html.
func (c *Client) Fetch(ctx context.Context, url string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", err
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := gate(resp); err != nil {
		return "", "", err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return "", "", err
	}

	return string(body), resp.Request.URL.String(), nil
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
