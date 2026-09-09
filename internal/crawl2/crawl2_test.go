package crawl2

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
)

const host = "https://crawlme.monzo.com"

var errNoSuchPage = errors.New("no such page")

// fakeFetcher serves a site from memory. It records every fetch and the peak number of
// concurrent ones, which is how the concurrency bound is asserted without a network.
type fakeFetcher struct {
	pages     map[string]string
	redirects map[string]string
	finalURLs map[string]string
	delays    map[string]time.Duration

	mu       sync.Mutex
	fetched  []string
	inFlight int
	peak     int
}

func (f *fakeFetcher) Fetch(_ context.Context, u string) (string, string, error) {
	f.mu.Lock()
	f.fetched = append(f.fetched, u)
	f.inFlight++
	if f.inFlight > f.peak {
		f.peak = f.inFlight
	}
	delay := f.delays[u]
	f.mu.Unlock()

	time.Sleep(delay)

	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()

	final := u
	if r, ok := f.redirects[u]; ok {
		final = r
	}

	html, ok := f.pages[final]
	if !ok {
		return "", "", fmt.Errorf("%w: %s", errNoSuchPage, final)
	}
	if r, ok := f.finalURLs[final]; ok {
		return html, r, nil
	}

	return html, final, nil
}

func (f *fakeFetcher) count(u string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0
	for _, got := range f.fetched {
		if got == u {
			n++
		}
	}
	return n
}

type reported struct {
	depth int
	page  crawl.Page
}

// recordingReporter locks where crawl's equivalent does not: with no wave barrier, Report is
// called from the workers rather than between waves.
type recordingReporter struct {
	mu   sync.Mutex
	seen []reported
}

func (r *recordingReporter) Report(depth int, pages []crawl.Page) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, p := range pages {
		r.seen = append(r.seen, reported{depth: depth, page: p})
	}
}

// urls returns every reported URL, sorted — arrival order is not deterministic and no
// assertion may depend on it.
func (r *recordingReporter) urls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]string, len(r.seen))
	for i, s := range r.seen {
		out[i] = s.page.URL
	}
	slices.Sort(out)
	return out
}

func (r *recordingReporter) find(t *testing.T, u string) reported {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, s := range r.seen {
		if s.page.URL == u {
			return s
		}
	}
	t.Fatalf("page %q was not reported", u)
	return reported{}
}

// links builds a page whose body links to each href in turn.
func links(hrefs ...string) string {
	var b strings.Builder
	b.WriteString("<html><body>")
	for _, h := range hrefs {
		fmt.Fprintf(&b, `<a href=%q>x</a>`, h)
	}
	b.WriteString("</body></html>")
	return b.String()
}

func unlimited() Config {
	return Config{Concurrency: 4, MaxDepth: -1, MaxPages: -1}
}

func run(t *testing.T, f *fakeFetcher, cfg Config, start string) *recordingReporter {
	t.Helper()

	r := &recordingReporter{}
	if err := New(f, r, cfg).Crawl(t.Context(), start); err != nil {
		t.Fatalf("Crawl(%q): unexpected error %v", start, err)
	}
	return r
}

func wantURLs(t *testing.T, r *recordingReporter, want []string) {
	t.Helper()

	if got := r.urls(); !slices.Equal(got, want) {
		t.Errorf("reported = %q, want %q", got, want)
	}
}

func TestCrawlReportsEveryPageOnce(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":          links("/about", "/blog"),
		host + "/about":     links("/"),
		host + "/blog":      links("/blog/post"),
		host + "/blog/post": links("/blog"),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/about", host + "/blog", host + "/blog/post"})
}

func TestCrawlNormalisesStartURL(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{host + "/": links()}}

	r := run(t, f, unlimited(), "  HTTPS://CrawlMe.Monzo.com:443#top  ")

	wantURLs(t, r, []string{host + "/"})
}

func TestCrawlCycle(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/a": links("/b"),
		host + "/b": links("/a"),
	}}

	r := run(t, f, unlimited(), host+"/a")

	wantURLs(t, r, []string{host + "/a", host + "/b"})
	if n := f.count(host + "/a"); n != 1 {
		t.Errorf("fetched %s %d times, want 1", host+"/a", n)
	}
}

func TestCrawlSelfLink(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{host + "/": links("/", "/a")}, delays: nil}
	f.pages[host+"/a"] = links()

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/a"})
	if n := f.count(host + "/"); n != 1 {
		t.Errorf("fetched %s %d times, want 1", host+"/", n)
	}
}

func TestCrawlSharedLinkFetchedOnce(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":       links("/a", "/b", "/c"),
		host + "/a":      links("/shared"),
		host + "/b":      links("/shared"),
		host + "/c":      links("/shared"),
		host + "/shared": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/a", host + "/b", host + "/c", host + "/shared"})
	if n := f.count(host + "/shared"); n != 1 {
		t.Errorf("fetched %s %d times, want 1", host+"/shared", n)
	}
}

func TestCrawlExternalLinksReportedNotFetched(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("https://facebook.com/monzo", "https://monzo.com/", "/a"),
		host + "/a": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/a"})

	want := []string{"https://facebook.com/monzo", "https://monzo.com/", host + "/a"}
	if got := r.find(t, host+"/").page.Links; !slices.Equal(got, want) {
		t.Errorf("links = %q, want %q", got, want)
	}
	if n := f.count("https://facebook.com/monzo"); n != 0 {
		t.Errorf("fetched an external link %d times, want 0", n)
	}
}

func TestCrawlMaxDepth(t *testing.T) {
	tests := []struct {
		name     string
		maxDepth int
		want     []string
	}{
		{"unlimited", -1, []string{host + "/", host + "/a", host + "/b", host + "/c"}},
		{"start page only", 0, []string{host + "/"}},
		{"one level", 1, []string{host + "/", host + "/a"}},
		{"two levels", 2, []string{host + "/", host + "/a", host + "/b"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{
				host + "/":  links("/a"),
				host + "/a": links("/b"),
				host + "/b": links("/c"),
				host + "/c": links(),
			}}

			r := run(t, f, Config{Concurrency: 4, MaxDepth: tt.maxDepth, MaxPages: -1}, host+"/")

			wantURLs(t, r, tt.want)
			for _, s := range r.seen {
				if tt.maxDepth >= 0 && s.depth > tt.maxDepth {
					t.Errorf("page %q reported at depth %d, want at most %d", s.page.URL, s.depth, tt.maxDepth)
				}
			}
		})
	}
}

func TestCrawlMaxPages(t *testing.T) {
	tests := []struct {
		name     string
		maxPages int
		want     []string
	}{
		{"unlimited", -1, []string{host + "/", host + "/a", host + "/b", host + "/c"}},
		{"start page only", 1, []string{host + "/"}},
		{"two pages", 2, []string{host + "/", host + "/a"}},
		{"above the site", 9, []string{host + "/", host + "/a", host + "/b", host + "/c"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{
				host + "/":  links("/a", "/b", "/c"),
				host + "/a": links(),
				host + "/b": links(),
				host + "/c": links(),
			}}

			r := run(t, f, Config{Concurrency: 4, MaxDepth: -1, MaxPages: tt.maxPages}, host+"/")

			wantURLs(t, r, tt.want)
		})
	}
}

func TestCrawlFailedPageIsReported(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("/gone", "/a"),
		host + "/a": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/a", host + "/gone"})

	failed := r.find(t, host+"/gone").page
	if !errors.Is(failed.Err, errNoSuchPage) {
		t.Errorf("err = %v, want %v", failed.Err, errNoSuchPage)
	}
	if failed.Links != nil {
		t.Errorf("links = %q, want none", failed.Links)
	}
}

func TestCrawlFailedStartPageIsNotAnError(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{}}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/"})
	if err := r.find(t, host+"/").page.Err; !errors.Is(err, errNoSuchPage) {
		t.Errorf("err = %v, want %v", err, errNoSuchPage)
	}
}

func TestCrawlRedirect(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":    links("/old"),
			host + "/new": links("/"),
		},
		redirects: map[string]string{host + "/old": host + "/new"},
	}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/old"})

	page := r.find(t, host+"/old").page
	if page.RedirectURL != host+"/new" {
		t.Errorf("redirect url = %q, want %q", page.RedirectURL, host+"/new")
	}
	if n := f.count(host + "/new"); n != 0 {
		t.Errorf("fetched the redirect target %d times, want 0", n)
	}
}

func TestCrawlRedirectOffHostYieldsNoLinks(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":                links("/gone"),
			"https://elsewhere.com/x": links("/a", "/b"),
		},
		redirects: map[string]string{host + "/gone": "https://elsewhere.com/x"},
	}

	r := run(t, f, unlimited(), host+"/")

	wantURLs(t, r, []string{host + "/", host + "/gone"})
	if got := r.find(t, host+"/gone").page.Links; got != nil {
		t.Errorf("links = %q, want none", got)
	}
}

func TestCrawlUnusableFinalURL(t *testing.T) {
	tests := []struct {
		name  string
		final string
	}{
		{"unparseable", "://nope"},
		{"not http", "ftp://crawlme.monzo.com/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{
				pages:     map[string]string{host + "/": links()},
				finalURLs: map[string]string{host + "/": tt.final},
			}

			r := run(t, f, unlimited(), host+"/")

			if err := r.find(t, host+"/").page.Err; err == nil {
				t.Errorf("err = nil, want a final url error")
			}
		})
	}
}

func TestCrawlUnusableStartURL(t *testing.T) {
	tests := []struct {
		name  string
		start string
	}{
		{"unparseable", "://nope"},
		{"not http", "ftp://crawlme.monzo.com/"},
		{"empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{}}

			err := New(f, &recordingReporter{}, unlimited()).Crawl(t.Context(), tt.start)
			if err == nil {
				t.Errorf("Crawl(%q) = nil, want an error", tt.start)
			}
		})
	}
}

func TestCrawlIsReusable(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("/a"),
		host + "/a": links(),
	}}

	r := &recordingReporter{}
	c := New(f, r, unlimited())

	for range 2 {
		if err := c.Crawl(t.Context(), host+"/"); err != nil {
			t.Fatalf("Crawl: unexpected error %v", err)
		}
	}

	want := []string{host + "/", host + "/", host + "/a", host + "/a"}
	wantURLs(t, r, want)
}

func TestCrawlBoundsConcurrency(t *testing.T) {
	pages := map[string]string{}
	delays := map[string]time.Duration{}

	var hrefs []string
	for i := range 40 {
		u := fmt.Sprintf("/p/%d", i)
		hrefs = append(hrefs, u)
		pages[host+u] = links()
		delays[host+u] = 2 * time.Millisecond
	}
	pages[host+"/"] = links(hrefs...)

	const concurrency = 4
	f := &fakeFetcher{pages: pages, delays: delays}

	run(t, f, Config{Concurrency: concurrency, MaxDepth: -1, MaxPages: -1}, host+"/")

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.peak > concurrency {
		t.Errorf("peak in-flight = %d, want at most %d", f.peak, concurrency)
	}
}

// site generates n interlinked pages, every one of them repeating the same nav block, so most
// links on most pages have already been claimed by the time they are seen.
func site(n, fanout int) map[string]string {
	nav := make([]string, fanout)
	for i := range nav {
		nav[i] = fmt.Sprintf("/p/%d", i)
	}

	pages := make(map[string]string, n+1)
	for i := range n {
		pages[fmt.Sprintf("%s/p/%d", host, i)] = links(append(slices.Clone(nav), fmt.Sprintf("/p/%d", (i+fanout)%n))...)
	}
	pages[host+"/"] = links(nav...)

	return pages
}

// TestCrawlHighConcurrency is the race-detector canary. Unlike crawl's equivalent it is
// load-bearing: visited and claimed are genuinely shared here, not owned by one goroutine.
func TestCrawlHighConcurrency(t *testing.T) {
	f := &fakeFetcher{pages: site(500, 20)}

	r := run(t, f, Config{Concurrency: 64, MaxDepth: -1, MaxPages: -1}, host+"/")

	if got := len(r.urls()); got != 501 {
		t.Errorf("reported %d pages, want 501", got)
	}
	for _, u := range r.urls() {
		if n := f.count(u); n != 1 {
			t.Errorf("fetched %s %d times, want 1", u, n)
		}
	}
}
