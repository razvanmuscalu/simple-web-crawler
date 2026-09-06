package crawl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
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

func (f *fakeFetcher) visits() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	got := slices.Clone(f.fetched)
	slices.Sort(got)
	return got
}

type wave struct {
	depth int
	pages []Page
}

// recordingReporter needs no lock: Report is only ever called from the goroutine running
// Crawl, between waves.
type recordingReporter struct{ waves []wave }

func (r *recordingReporter) Report(depth int, pages []Page) {
	r.waves = append(r.waves, wave{depth: depth, pages: pages})
}

func (r *recordingReporter) urls() [][]string {
	out := make([][]string, len(r.waves))
	for i, w := range r.waves {
		out[i] = make([]string, len(w.pages))
		for j, p := range w.pages {
			out[i][j] = p.URL
		}
	}
	return out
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

func wantWaves(t *testing.T, r *recordingReporter, want [][]string) {
	t.Helper()

	got := r.urls()
	if len(got) != len(want) {
		t.Fatalf("waves = %q, want %q", got, want)
	}
	for i := range got {
		if !slices.Equal(got[i], want[i]) {
			t.Fatalf("waves = %q, want %q", got, want)
		}
		if r.waves[i].depth != i {
			t.Errorf("wave %d reported at depth %d", i, r.waves[i].depth)
		}
	}
}

func page(t *testing.T, r *recordingReporter, u string) Page {
	t.Helper()

	for _, w := range r.waves {
		for _, p := range w.pages {
			if p.URL == u {
				return p
			}
		}
	}
	t.Fatalf("page %q was not reported", u)
	return Page{}
}

func TestCrawlWaves(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":          links("/about", "/blog"),
		host + "/about":     links("/"),
		host + "/blog":      links("/blog/post"),
		host + "/blog/post": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{
		{host + "/"},
		{host + "/about", host + "/blog"},
		{host + "/blog/post"},
	})

	if got := page(t, r, host+"/").Links; !slices.Equal(got, []string{host + "/about", host + "/blog"}) {
		t.Errorf("links of / = %q", got)
	}
}

func TestCrawlNormalisesStartURL(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{host + "/": links()}}

	r := run(t, f, unlimited(), "https://CrawlMe.Monzo.com:443#top")

	wantWaves(t, r, [][]string{{host + "/"}})
}

func TestCrawlCycle(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/a": links("/b"),
		host + "/b": links("/a"),
	}}

	r := run(t, f, unlimited(), host+"/a")

	wantWaves(t, r, [][]string{{host + "/a"}, {host + "/b"}})
	for _, u := range []string{host + "/a", host + "/b"} {
		if got := f.count(u); got != 1 {
			t.Errorf("fetched %q %d times, want 1", u, got)
		}
	}
}

func TestCrawlSelfLink(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("/", "", "/x"),
		host + "/x": links("/x"),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}, {host + "/x"}})
	if got := f.count(host + "/"); got != 1 {
		t.Errorf("fetched / %d times, want 1", got)
	}
}

func TestCrawlSharedLinkFetchedOnce(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("/a", "/b"),
		host + "/a": links("/c"),
		host + "/b": links("/c"),
		host + "/c": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{
		{host + "/"},
		{host + "/a", host + "/b"},
		{host + "/c"},
	})
	if got := f.count(host + "/c"); got != 1 {
		t.Errorf("fetched /c %d times, want 1", got)
	}
}

func TestCrawlExternalLinksReportedNotFetched(t *testing.T) {
	external := []string{
		"https://monzo.com/",
		"https://www.monzo.com/",
		"https://community.monzo.com/",
		"https://facebook.com/monzo",
		"https://crawlme.monzo.com:8080/a",
	}
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links(append([]string{"/a"}, external...)...),
		host + "/a": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	if got, want := page(t, r, host+"/").Links, append([]string{host + "/a"}, external...); !slices.Equal(got, want) {
		t.Errorf("links of / = %q, want %q", got, want)
	}
	if got, want := f.visits(), []string{host + "/", host + "/a"}; !slices.Equal(got, want) {
		t.Errorf("fetched %q, want %q", got, want)
	}
}

func TestCrawlMaxDepth(t *testing.T) {
	tests := []struct {
		name     string
		maxDepth int
		want     [][]string
	}{
		{"start page only", 0, [][]string{{host + "/"}}},
		{"one level", 1, [][]string{{host + "/"}, {host + "/a"}}},
		{"two levels", 2, [][]string{{host + "/"}, {host + "/a"}, {host + "/b"}}},
		{"beyond the site", 5, [][]string{{host + "/"}, {host + "/a"}, {host + "/b"}}},
		{"unlimited", -1, [][]string{{host + "/"}, {host + "/a"}, {host + "/b"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{
				host + "/":  links("/a"),
				host + "/a": links("/b"),
				host + "/b": links(),
			}}

			cfg := unlimited()
			cfg.MaxDepth = tt.maxDepth

			wantWaves(t, run(t, f, cfg, host+"/"), tt.want)
		})
	}
}

func TestCrawlMaxPages(t *testing.T) {
	tests := []struct {
		name     string
		maxPages int
		want     [][]string
	}{
		{"start page only", 1, [][]string{{host + "/"}}},
		{"truncates mid wave", 2, [][]string{{host + "/"}, {host + "/a"}}},
		{"truncates later in the wave", 3, [][]string{{host + "/"}, {host + "/a", host + "/b"}}},
		{"exactly one wave", 4, [][]string{{host + "/"}, {host + "/a", host + "/b", host + "/c"}}},
		{"whole site", 7, [][]string{
			{host + "/"},
			{host + "/a", host + "/b", host + "/c"},
			{host + "/d", host + "/e", host + "/f"},
		}},
		{"unlimited", -1, [][]string{
			{host + "/"},
			{host + "/a", host + "/b", host + "/c"},
			{host + "/d", host + "/e", host + "/f"},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{
				host + "/":  links("/a", "/b", "/c"),
				host + "/a": links("/d"),
				host + "/b": links("/e"),
				host + "/c": links("/f"),
				host + "/d": links(),
				host + "/e": links(),
				host + "/f": links(),
			}}

			cfg := unlimited()
			cfg.MaxPages = tt.maxPages

			wantWaves(t, run(t, f, cfg, host+"/"), tt.want)

			if got := len(f.visits()); tt.maxPages >= 0 && got > tt.maxPages {
				t.Errorf("fetched %d pages, want at most %d", got, tt.maxPages)
			}
		})
	}
}

func TestCrawlFailedPageIsReported(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":     links("/bad", "/good"),
		host + "/good": links("/deep"),
		host + "/deep": links(),
	}}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{
		{host + "/"},
		{host + "/bad", host + "/good"},
		{host + "/deep"},
	})

	bad := page(t, r, host+"/bad")
	if !errors.Is(bad.Err, errNoSuchPage) {
		t.Errorf("Err of /bad = %v, want %v", bad.Err, errNoSuchPage)
	}
	if bad.Links != nil {
		t.Errorf("links of /bad = %q, want nil", bad.Links)
	}
	if bad.RedirectURL != "" {
		t.Errorf("redirect of /bad = %q, want empty", bad.RedirectURL)
	}
}

func TestCrawlFailedStartPageIsNotAnError(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{}}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}})
	if err := page(t, r, host+"/").Err; !errors.Is(err, errNoSuchPage) {
		t.Errorf("Err of / = %v, want %v", err, errNoSuchPage)
	}
}

func TestCrawlBoundsConcurrency(t *testing.T) {
	const children = 12

	hrefs := make([]string, children)
	pages := map[string]string{}
	delays := map[string]time.Duration{}
	for i := range children {
		u := fmt.Sprintf("/p%02d", i)
		hrefs[i] = u
		pages[host+u] = links()
		delays[host+u] = 10 * time.Millisecond
	}
	pages[host+"/"] = links(hrefs...)

	f := &fakeFetcher{pages: pages, delays: delays}

	cfg := unlimited()
	cfg.Concurrency = 3
	run(t, f, cfg, host+"/")

	if f.peak > cfg.Concurrency {
		t.Errorf("peak in-flight = %d, want at most %d", f.peak, cfg.Concurrency)
	}
	if f.peak < 2 {
		t.Errorf("peak in-flight = %d, want the fetches to have overlapped", f.peak)
	}
}

func TestCrawlSortsWaveRegardlessOfCompletionOrder(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":  links("/z", "/a"),
			host + "/a": links(),
			host + "/z": links(),
		},
		delays: map[string]time.Duration{host + "/a": 20 * time.Millisecond},
	}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}, {host + "/a", host + "/z"}})
}

func TestCrawlRedirect(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":    links("/old"),
			host + "/new": links("x"),
			host + "/x":   links("/new"),
		},
		redirects: map[string]string{host + "/old": host + "/new"},
	}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}, {host + "/old"}, {host + "/x"}})

	old := page(t, r, host+"/old")
	if old.RedirectURL != host+"/new" {
		t.Errorf("redirect of /old = %q, want %q", old.RedirectURL, host+"/new")
	}
	if got := old.Links; !slices.Equal(got, []string{host + "/x"}) {
		t.Errorf("links of /old = %q, want %q", got, []string{host + "/x"})
	}
	if got := f.count(host + "/new"); got != 0 {
		t.Errorf("fetched /new %d times, want 0", got)
	}
}

func TestCrawlRedirectToSameURL(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{host + "/": links()}}

	r := run(t, f, unlimited(), host+"/")

	if got := page(t, r, host+"/").RedirectURL; got != "" {
		t.Errorf("redirect of / = %q, want empty", got)
	}
}

func TestCrawlRedirectOffHostYieldsNoLinks(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":            links("/gone"),
			"https://monzo.com/x": links("/a", "/b"),
		},
		redirects: map[string]string{host + "/gone": "https://monzo.com/x"},
	}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}, {host + "/gone"}})

	gone := page(t, r, host+"/gone")
	if gone.RedirectURL != "https://monzo.com/x" {
		t.Errorf("redirect of /gone = %q, want %q", gone.RedirectURL, "https://monzo.com/x")
	}
	if gone.Links != nil {
		t.Errorf("links of /gone = %q, want nil", gone.Links)
	}
	if gone.Err != nil {
		t.Errorf("Err of /gone = %v, want nil", gone.Err)
	}
}

func TestCrawlUnusableFinalURL(t *testing.T) {
	tests := []struct {
		name  string
		final string
	}{
		{"unparseable", "http://[::1"},
		{"not http", "ftp://crawlme.monzo.com/a"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{
				pages:     map[string]string{host + "/": links()},
				finalURLs: map[string]string{host + "/": tt.final},
			}

			r := run(t, f, unlimited(), host+"/")

			p := page(t, r, host+"/")
			if p.Err == nil {
				t.Fatalf("Err of / = nil, want an error naming %q", tt.final)
			}
			if !strings.Contains(p.Err.Error(), tt.final) {
				t.Errorf("Err of / = %v, want it to name %q", p.Err, tt.final)
			}
		})
	}
}

func TestCrawlUnusableStartURL(t *testing.T) {
	tests := []struct {
		name  string
		start string
	}{
		{"unparseable", "http://[::1"},
		{"mailto", "mailto:hi@monzo.com"},
		{"ftp", "ftp://crawlme.monzo.com/"},
		{"empty", ""},
		{"relative", "/a"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeFetcher{pages: map[string]string{host + "/": links()}}
			r := &recordingReporter{}

			err := New(f, r, unlimited()).Crawl(t.Context(), tt.start)
			if err == nil {
				t.Fatalf("Crawl(%q) = nil, want an error", tt.start)
			}
			if len(f.visits()) != 0 {
				t.Errorf("fetched %q, want nothing", f.visits())
			}
			if len(r.waves) != 0 {
				t.Errorf("reported %d waves, want none", len(r.waves))
			}
		})
	}
}

func TestCrawlIsReusable(t *testing.T) {
	f := &fakeFetcher{pages: map[string]string{
		host + "/":  links("/a"),
		host + "/a": links(),
	}}
	c := New(f, &recordingReporter{}, unlimited())

	for range 2 {
		r := &recordingReporter{}
		c.reporter = r
		if err := c.Crawl(t.Context(), host+"/"); err != nil {
			t.Fatalf("Crawl: unexpected error %v", err)
		}
		wantWaves(t, r, [][]string{{host + "/"}, {host + "/a"}})
	}
}

// TestCrawlRedirectTargetLinkedInSameWave pins the ordering that makes a redirect target
// unfetchable under its own name even when another page in the same wave links to it. Every
// RedirectURL in a wave is marked before anything in that wave is claimed, so the outcome no
// longer depends on which fetch finished first.
func TestCrawlRedirectTargetLinkedInSameWave(t *testing.T) {
	f := &fakeFetcher{
		pages: map[string]string{
			host + "/":  links("/a", "/b"),
			host + "/a": links("/x"),
			host + "/x": links(),
		},
		redirects: map[string]string{host + "/b": host + "/x"},
	}

	r := run(t, f, unlimited(), host+"/")

	wantWaves(t, r, [][]string{{host + "/"}, {host + "/a", host + "/b"}})

	if got := f.count(host + "/x"); got != 0 {
		t.Errorf("fetched /x %d times, want 0", got)
	}
}

// TestCrawlHighConcurrency runs a wide site at a worker count far above the default. The
// engine holds no lock, so this is the test that would surface a bad concurrent write to
// wave[i] when run under -race.
func TestCrawlHighConcurrency(t *testing.T) {
	const pages = 500

	f := &benchFetcher{pages: benchSite(pages, 20)}
	r := &recordingReporter{}

	cfg := Config{Concurrency: 64, MaxDepth: -1, MaxPages: -1}
	if err := New(f, r, cfg).Crawl(t.Context(), host+"/"); err != nil {
		t.Fatalf("Crawl: unexpected error %v", err)
	}

	seen := make(map[string]struct{})
	for _, w := range r.waves {
		if !slices.IsSortedFunc(w.pages, func(a, b Page) int { return strings.Compare(a.URL, b.URL) }) {
			t.Errorf("wave %d is not sorted by URL", w.depth)
		}
		for _, p := range w.pages {
			if p.URL == "" {
				t.Fatalf("wave %d holds a zero-valued Page: a slot was never written", w.depth)
			}
			if p.Err != nil {
				t.Errorf("page %q: unexpected error %v", p.URL, p.Err)
			}
			if _, dup := seen[p.URL]; dup {
				t.Errorf("page %q reported twice", p.URL)
			}
			seen[p.URL] = struct{}{}
		}
	}

	if len(seen) != pages+1 {
		t.Errorf("reported %d distinct pages, want %d", len(seen), pages+1)
	}
}
