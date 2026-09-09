package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// site serves a three-level chain, which is enough to see --max-depth and --max-pages take
// effect through the flag plumbing.
func site(t *testing.T) *httptest.Server {
	t.Helper()

	pages := map[string]string{
		"/":  `<a href="/a">a</a>`,
		"/a": `<a href="/b">b</a>`,
		"/b": ``,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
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

func TestRunRejectsBadArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no start url", nil},
		{"only flags", []string{"--max-depth=1"}},
		{"two start urls", []string{"https://crawlme.monzo.com/", "https://monzo.com/"}},
		{"unparseable start url", []string{"http://[::1"}},
		{"start url is not http", []string{"mailto:hi@monzo.com"}},
		{"unknown flag", []string{"--depth=1", "https://crawlme.monzo.com/"}},
		{"non-numeric concurrency", []string{"--concurrency=abc", "https://crawlme.monzo.com/"}},
		{"zero concurrency", []string{"--concurrency=0", "https://crawlme.monzo.com/"}},
		{"negative concurrency", []string{"--concurrency=-1", "https://crawlme.monzo.com/"}},
		{"zero timeout", []string{"--timeout=0", "https://crawlme.monzo.com/"}},
		{"negative timeout", []string{"--timeout=-1s", "https://crawlme.monzo.com/"}},
		{"unparseable timeout", []string{"--timeout=soon", "https://crawlme.monzo.com/"}},
		{"negative rate", []string{"--rate=-1", "https://crawlme.monzo.com/"}},
		{"non-numeric rate", []string{"--rate=slow", "https://crawlme.monzo.com/"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			if err := Run(t.Context(), tt.args, &buf); err == nil {
				t.Fatalf("Run(%q) = nil, want an error", tt.args)
			}
			if buf.Len() != 0 {
				t.Errorf("Run(%q) wrote %q, want nothing", tt.args, buf.String())
			}
		})
	}
}

func TestRunFlags(t *testing.T) {
	srv := site(t)

	tests := []struct {
		name  string
		flags []string
		want  []string
	}{
		{"defaults crawl the whole site", nil, []string{"/", "/a", "/b"}},
		{"max-depth stops the crawl", []string{"--max-depth=1"}, []string{"/", "/a"}},
		{"max-pages caps the crawl", []string{"--max-pages=1"}, []string{"/"}},
		{"concurrency is accepted", []string{"--concurrency=1"}, []string{"/", "/a", "/b"}},
		{"timeout is accepted", []string{"--timeout=5s"}, []string{"/", "/a", "/b"}},
		{"rate is accepted", []string{"--rate=100"}, []string{"/", "/a", "/b"}},
		{"rate can be unlimited", []string{"--rate=0"}, []string{"/", "/a", "/b"}},
		{"robots can be turned off", []string{"--robots=false"}, []string{"/", "/a", "/b"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			if err := Run(t.Context(), append(tt.flags, srv.URL+"/"), &buf); err != nil {
				t.Fatalf("Run(%q): unexpected error %v", tt.flags, err)
			}

			var got []string
			for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
				if strings.HasPrefix(line, srv.URL) {
					got = append(got, strings.TrimPrefix(line, srv.URL))
				}
			}
			if len(got) != len(tt.want) {
				t.Fatalf("pages = %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("pages = %q, want %q", got, tt.want)
				}
			}
		})
	}
}

func TestRunUnreachableStartPageIsReportedNotReturned(t *testing.T) {
	srv := site(t)
	srv.Close()

	var buf bytes.Buffer
	if err := Run(t.Context(), []string{srv.URL + "/"}, &buf); err != nil {
		t.Fatalf("Run: unexpected error %v", err)
	}

	if got := buf.String(); !strings.HasPrefix(got, "  ERROR "+srv.URL+"/: ") {
		t.Errorf("output = %q, want an ERROR line for the start page", got)
	}
}

func TestRunHelp(t *testing.T) {
	var buf bytes.Buffer

	if err := Run(t.Context(), []string{"-h"}, &buf); err != nil {
		t.Fatalf("Run(-h): unexpected error %v", err)
	}

	got := buf.String()
	if !strings.HasPrefix(got, usage) {
		t.Errorf("output = %q, want it to start with %q", got, usage)
	}
	for _, flag := range []string{"-concurrency", "-max-depth", "-max-pages", "-timeout", "-rate", "-robots"} {
		if !strings.Contains(got, flag) {
			t.Errorf("output = %q, want it to document %s", got, flag)
		}
	}
}

// TestRun2 covers what is Run2's own: parse is shared with Run and exercised above, so what is
// left is that a usage problem still comes back as an error, that help still prints, and that
// the flags reach the crawl2 engine. Pages are sorted before comparison because crawl2 reports
// them as they land.
func TestRun2(t *testing.T) {
	srv := site(t)

	t.Run("rejects a bad argument", func(t *testing.T) {
		var buf bytes.Buffer

		if err := Run2(t.Context(), []string{"--concurrency=0", srv.URL + "/"}, &buf); err == nil {
			t.Fatal("Run2 = nil, want an error")
		}
	})

	t.Run("prints help", func(t *testing.T) {
		var buf bytes.Buffer

		if err := Run2(t.Context(), []string{"-h"}, &buf); err != nil {
			t.Fatalf("Run2(-h): unexpected error %v", err)
		}
		if got := buf.String(); !strings.HasPrefix(got, usage) {
			t.Errorf("output = %q, want it to start with %q", got, usage)
		}
	})

	tests := []struct {
		name  string
		flags []string
		want  []string
	}{
		{"defaults crawl the whole site", nil, []string{"/", "/a", "/b"}},
		{"max-depth stops the crawl", []string{"--max-depth=1"}, []string{"/", "/a"}},
		{"max-pages caps the crawl", []string{"--max-pages=1"}, []string{"/"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer

			if err := Run2(t.Context(), append(tt.flags, srv.URL+"/"), &buf); err != nil {
				t.Fatalf("Run2(%q): unexpected error %v", tt.flags, err)
			}

			var got []string
			for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
				if strings.HasPrefix(line, srv.URL) {
					got = append(got, strings.TrimPrefix(line, srv.URL))
				}
			}
			slices.Sort(got)

			if !slices.Equal(got, tt.want) {
				t.Errorf("pages = %q, want %q", got, tt.want)
			}
		})
	}
}
