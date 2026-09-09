package app

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// newSite serves the site both end-to-end tests crawl: a link cycle, an external link, a
// fragment duplicate, a mailto, a 404, a non-HTML page and a robots.txt exclusion.
func newSite(t *testing.T) *httptest.Server {
	t.Helper()

	html := map[string]string{
		"/": `<a href="/about">about</a>
		      <a href="/blog">blog</a>
		      <a href="/missing">missing</a>
		      <a href="/private">private</a>
		      <a href="/data.json">data</a>
		      <a href="https://facebook.com/monzo">facebook</a>
		      <a href="/about#again">about again</a>
		      <a href="mailto:hi@monzo.com">mail</a>`,
		"/blog":      `<a href="/blog/post">post</a>`,
		"/blog/post": `<a href="/blog">back</a>`,
		"/about":     `<a href="/">home</a>`,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "User-agent: *\nDisallow: /private\n")
			return
		}

		if r.URL.Path == "/data.json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"links":[]}`))
			return
		}

		body, ok := html[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return srv
}

// TestE2ECrawlsSite drives the whole program against a real server: link, fetch, crawl,
// report and the wiring in Run, asserting the exact bytes a user would see.
func TestE2ECrawlsSite(t *testing.T) {
	srv := newSite(t)

	var buf bytes.Buffer
	if err := Run(t.Context(), []string{srv.URL + "/"}, &buf); err != nil {
		t.Fatalf("Run: unexpected error %v", err)
	}

	want := fmt.Sprintf(`%[1]s/
  %[1]s/about
  %[1]s/blog
  %[1]s/missing
  %[1]s/private
  %[1]s/data.json
  https://facebook.com/monzo

%[1]s/about
  %[1]s/

%[1]s/blog
  %[1]s/blog/post

  ERROR %[1]s/data.json: unexpected content type "application/json"

  ERROR %[1]s/missing: unexpected status 404

  ERROR %[1]s/private: disallowed by robots.txt

%[1]s/blog/post
  %[1]s/blog

`, srv.URL)

	if got := buf.String(); got != want {
		t.Errorf("output =\n%s\nwant\n%s", got, want)
	}
}

// TestE2ECrawl2CrawlsSite drives Run2 over the same site. It asserts the same set of blocks as
// TestE2ECrawlsSite rather than the same bytes: removing the wave barrier is what costs the
// sorted, depth-grouped output of requirements.md §5, so only the set survives.
func TestE2ECrawl2CrawlsSite(t *testing.T) {
	srv := newSite(t)

	var buf bytes.Buffer
	if err := Run2(t.Context(), []string{srv.URL + "/"}, &buf); err != nil {
		t.Fatalf("Run2: unexpected error %v", err)
	}

	want := []string{
		fmt.Sprintf("%[1]s/\n  %[1]s/about\n  %[1]s/blog\n  %[1]s/missing\n  %[1]s/private\n  %[1]s/data.json\n  https://facebook.com/monzo", srv.URL),
		fmt.Sprintf("%[1]s/about\n  %[1]s/", srv.URL),
		fmt.Sprintf("%[1]s/blog\n  %[1]s/blog/post", srv.URL),
		fmt.Sprintf("%[1]s/blog/post\n  %[1]s/blog", srv.URL),
		fmt.Sprintf(`  ERROR %[1]s/data.json: unexpected content type "application/json"`, srv.URL),
		fmt.Sprintf("  ERROR %[1]s/missing: unexpected status 404", srv.URL),
		fmt.Sprintf("  ERROR %[1]s/private: disallowed by robots.txt", srv.URL),
	}
	slices.Sort(want)

	got := strings.Split(strings.TrimSuffix(buf.String(), "\n\n"), "\n\n")
	slices.Sort(got)

	if !slices.Equal(got, want) {
		t.Errorf("blocks =\n%q\nwant\n%q", got, want)
	}
}
