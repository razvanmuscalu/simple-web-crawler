package fetch

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
)

const robotsTxt = `User-agent: *
Disallow: /private
Disallow: /*/lp/
`

// robotsSite serves robotsTxt and HTML everywhere else, counting what was asked for.
type robotsSite struct {
	*httptest.Server
	robotsHits atomic.Int64
	pageHits   atomic.Int64
}

func newRobotsSite(t *testing.T, body string, status int) *robotsSite {
	t.Helper()

	site := &robotsSite{}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			site.robotsHits.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}

		site.pageHits.Add(1)
		htmlHandler(w, r)
	}))
	t.Cleanup(site.Close)

	return site
}

func robotsClient(timeout time.Duration) *Client {
	c := New(Config{Timeout: timeout, Robots: true})
	c.backoff = time.Millisecond

	return c
}

func TestRobotsGatesPaths(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr error
	}{
		{"allowed", "/a", nil},
		{"disallowed", "/private", ErrDisallowed},
		{"disallowed prefix", "/private/deep/page", ErrDisallowed},
		{"disallowed by wildcard", "/uk/lp/offer", ErrDisallowed},
		{"allowed near a wildcard", "/uk/lpx/offer", nil},
		{"root", "/", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site := newRobotsSite(t, robotsTxt, http.StatusOK)

			_, _, err := robotsClient(time.Second).Fetch(t.Context(), site.URL+tt.path)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}

			// A refusal must cost no request at all, not a request whose result is discarded.
			wantPageHits := int64(1)
			if tt.wantErr != nil {
				wantPageHits = 0
			}
			if got := site.pageHits.Load(); got != wantPageHits {
				t.Errorf("page requests = %d, want %d", got, wantPageHits)
			}
		})
	}
}

func TestRobotsStatus(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		status  int
		wantErr error
	}{
		{"absent", "404 page not found", http.StatusNotFound, nil},
		{"empty", "", http.StatusOK, nil},
		{"forbidden", "", http.StatusForbidden, nil},
		{"server error", "", http.StatusInternalServerError, ErrDisallowed},
		{"disallow everything", "User-agent: *\nDisallow: /\n", http.StatusOK, ErrDisallowed},
		{"disallow another agent", "User-agent: GPTBot\nDisallow: /\n", http.StatusOK, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			site := newRobotsSite(t, tt.body, tt.status)

			_, _, err := robotsClient(time.Second).Fetch(t.Context(), site.URL+"/a")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestRobotsFetchedOncePerHost(t *testing.T) {
	site := newRobotsSite(t, robotsTxt, http.StatusOK)
	c := robotsClient(time.Second)

	g := new(errgroup.Group)
	for i := range 8 {
		g.Go(func() error {
			_, _, err := c.Fetch(t.Context(), site.URL+"/a"+string(rune('0'+i)))
			return err
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}

	if got := site.robotsHits.Load(); got != 1 {
		t.Errorf("robots.txt requests = %d, want 1", got)
	}
	if got := site.pageHits.Load(); got != 8 {
		t.Errorf("page requests = %d, want 8", got)
	}
}

func TestRobotsDisabledFetchesNoRobotsTxt(t *testing.T) {
	site := newRobotsSite(t, "User-agent: *\nDisallow: /\n", http.StatusOK)

	if _, _, err := newTestClient(time.Second).Fetch(t.Context(), site.URL+"/private"); err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if got := site.robotsHits.Load(); got != 0 {
		t.Errorf("robots.txt requests = %d, want 0", got)
	}
}

// TestRobotsUnreachableAllowsCrawling covers the case the crawl must survive: robots.txt
// itself failing should not turn every page into a refusal.
func TestRobotsUnreachableAllowsCrawling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Errorf("Hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		htmlHandler(w, r)
	}))
	defer srv.Close()

	html, _, err := robotsClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
	if err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if html != page {
		t.Errorf("html = %q, want %q", html, page)
	}
}
