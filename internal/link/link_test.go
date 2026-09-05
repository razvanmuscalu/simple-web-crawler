package link

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parsing %q: %v", raw, err)
	}
	return u
}

func TestNormalise(t *testing.T) {
	tests := []struct {
		name string
		base string
		href string
		want string
		ok   bool
	}{
		{"absolute", "https://crawlme.monzo.com/a/b", "https://other.com/x", "https://other.com/x", true},
		{"root relative", "https://crawlme.monzo.com/a/b", "/x", "https://crawlme.monzo.com/x", true},
		{"path relative", "https://crawlme.monzo.com/a/b", "x", "https://crawlme.monzo.com/a/x", true},
		{"dot relative", "https://crawlme.monzo.com/a/b", "./x", "https://crawlme.monzo.com/a/x", true},
		{"parent relative", "https://crawlme.monzo.com/a/b/c", "../x", "https://crawlme.monzo.com/a/x", true},
		{"parent above root", "https://crawlme.monzo.com/a", "../../x", "https://crawlme.monzo.com/x", true},
		{"protocol relative", "https://crawlme.monzo.com/a", "//other.com/x", "https://other.com/x", true},
		{"protocol relative keeps scheme of base", "http://crawlme.monzo.com/a", "//other.com/x", "http://other.com/x", true},
		{"empty href is the page itself", "https://crawlme.monzo.com/a?q=1", "", "https://crawlme.monzo.com/a?q=1", true},
		{"fragment only", "https://crawlme.monzo.com/a", "#top", "https://crawlme.monzo.com/a", true},
		{"fragment dropped", "https://crawlme.monzo.com/", "/a#top", "https://crawlme.monzo.com/a", true},
		{"query kept", "https://crawlme.monzo.com/", "/list?page=2", "https://crawlme.monzo.com/list?page=2", true},
		{"query order untouched", "https://crawlme.monzo.com/", "/list?b=2&a=1", "https://crawlme.monzo.com/list?b=2&a=1", true},
		{"query and fragment", "https://crawlme.monzo.com/", "/list?page=2#foot", "https://crawlme.monzo.com/list?page=2", true},
		{"empty query kept", "https://crawlme.monzo.com/", "/list?", "https://crawlme.monzo.com/list?", true},
		{"empty path becomes slash", "https://crawlme.monzo.com/a", "https://other.com", "https://other.com/", true},
		{"scheme lowercased", "https://crawlme.monzo.com/", "HTTPS://Other.COM/x", "https://other.com/x", true},
		{"host lowercased", "https://crawlme.monzo.com/", "https://CrawlMe.Monzo.COM/x", "https://crawlme.monzo.com/x", true},
		{"path case preserved", "https://crawlme.monzo.com/", "/About/TEAM", "https://crawlme.monzo.com/About/TEAM", true},
		{"default https port stripped", "https://crawlme.monzo.com/", "https://crawlme.monzo.com:443/x", "https://crawlme.monzo.com/x", true},
		{"default http port stripped", "http://crawlme.monzo.com/", "http://crawlme.monzo.com:80/x", "http://crawlme.monzo.com/x", true},
		{"non default port kept", "https://crawlme.monzo.com/", "https://crawlme.monzo.com:8080/x", "https://crawlme.monzo.com:8080/x", true},
		{"http port 443 kept", "https://crawlme.monzo.com/", "http://crawlme.monzo.com:443/x", "http://crawlme.monzo.com:443/x", true},
		{"surrounding whitespace trimmed", "https://crawlme.monzo.com/", "  /x\n", "https://crawlme.monzo.com/x", true},
		{"trailing slash is significant", "https://crawlme.monzo.com/", "/x/", "https://crawlme.monzo.com/x/", true},
		{"mailto rejected", "https://crawlme.monzo.com/", "mailto:hi@monzo.com", "", false},
		{"tel rejected", "https://crawlme.monzo.com/", "tel:+441234567890", "", false},
		{"javascript rejected", "https://crawlme.monzo.com/", "javascript:void(0)", "", false},
		{"data rejected", "https://crawlme.monzo.com/", "data:text/plain,hi", "", false},
		{"ftp rejected", "https://crawlme.monzo.com/", "ftp://crawlme.monzo.com/x", "", false},
		{"unparseable brackets", "https://crawlme.monzo.com/", "http://[::1", "", false},
		{"unparseable control character", "https://crawlme.monzo.com/", "http://exa\x7fmple.com/", "", false},
		{"unparseable port", "https://crawlme.monzo.com/", "http://example.com:port/x", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Normalise(mustParse(t, tt.base), tt.href)
			if ok != tt.ok {
				t.Fatalf("Normalise(%q, %q) ok = %v, want %v", tt.base, tt.href, ok, tt.ok)
			}
			if got != tt.want {
				t.Errorf("Normalise(%q, %q) = %q, want %q", tt.base, tt.href, got, tt.want)
			}
		})
	}
}

func TestNormaliseIsIdempotent(t *testing.T) {
	base := mustParse(t, "https://crawlme.monzo.com/a/b")

	for _, href := range []string{"../x?q=1", "//OTHER.com", "https://crawlme.monzo.com:443/a#top"} {
		once, ok := Normalise(base, href)
		if !ok {
			t.Fatalf("Normalise(%q) reported false", href)
		}
		twice, ok := Normalise(mustParse(t, once), once)
		if !ok || twice != once {
			t.Errorf("re-normalising %q gave %q (ok=%v), want unchanged", once, twice, ok)
		}
	}
}

func TestSameHost(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"identical", "https://crawlme.monzo.com/a", "https://crawlme.monzo.com/b", true},
		{"case insensitive", "https://CrawlMe.Monzo.com/", "https://crawlme.monzo.com/", true},
		{"scheme ignored", "https://crawlme.monzo.com/", "http://crawlme.monzo.com/", true},
		{"implicit and explicit https port", "https://crawlme.monzo.com/", "https://crawlme.monzo.com:443/", true},
		{"implicit and explicit http port", "http://crawlme.monzo.com/", "http://crawlme.monzo.com:80/", true},
		{"default ports across schemes", "https://crawlme.monzo.com:443/", "http://crawlme.monzo.com:80/", true},
		{"parent domain", "https://crawlme.monzo.com/", "https://monzo.com/", false},
		{"www sibling", "https://crawlme.monzo.com/", "https://www.monzo.com/", false},
		{"other subdomain", "https://crawlme.monzo.com/", "https://community.monzo.com/", false},
		{"unrelated host", "https://crawlme.monzo.com/", "https://facebook.com/monzo", false},
		{"different port", "https://crawlme.monzo.com:8080/", "https://crawlme.monzo.com:9090/", false},
		{"non default port against implicit", "https://crawlme.monzo.com:8080/", "https://crawlme.monzo.com/", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := mustParse(t, tt.a), mustParse(t, tt.b)
			if got := SameHost(a, b); got != tt.want {
				t.Errorf("SameHost(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
			if got := SameHost(b, a); got != tt.want {
				t.Errorf("SameHost(%q, %q) = %v, want %v", tt.b, tt.a, got, tt.want)
			}
		})
	}
}

func TestExtract(t *testing.T) {
	const base = "https://crawlme.monzo.com/a/b"

	tests := []struct {
		name string
		base string
		body string
		want []string
	}{
		{
			name: "relative and absolute links",
			body: `<a href="/x">x</a><a href="y">y</a><a href="https://facebook.com/monzo">fb</a>`,
			want: []string{"https://crawlme.monzo.com/x", "https://crawlme.monzo.com/a/y", "https://facebook.com/monzo"},
		},
		{
			name: "base href absolute",
			body: `<html><head><base href="https://other.com/deep/"></head><body><a href="x">x</a></body></html>`,
			want: []string{"https://other.com/deep/x"},
		},
		{
			name: "base href relative",
			body: `<html><head><base href="/root/"></head><body><a href="x">x</a></body></html>`,
			want: []string{"https://crawlme.monzo.com/root/x"},
		},
		{
			name: "first base href wins",
			body: `<head><base href="/one/"><base href="/two/"></head><a href="x">x</a>`,
			want: []string{"https://crawlme.monzo.com/one/x"},
		},
		{
			name: "base href without value ignored",
			body: `<head><base target="_blank"></head><a href="x">x</a>`,
			want: []string{"https://crawlme.monzo.com/a/x"},
		},
		{
			name: "unparseable base href falls back to page url",
			body: `<head><base href="http://[::1"></head><a href="x">x</a>`,
			want: []string{"https://crawlme.monzo.com/a/x"},
		},
		{
			name: "base applies to links parsed before it",
			body: `<a href="x">x</a><base href="/root/">`,
			want: []string{"https://crawlme.monzo.com/root/x"},
		},
		{
			name: "anchor without href ignored",
			body: `<a name="top">top</a><a href="/x">x</a>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "only anchors are followed",
			body: `<link rel="stylesheet" href="/s.css"><script src="/s.js"></script>` +
				`<img src="/i.png"><iframe src="/f.html"></iframe>` +
				`<form action="/submit"></form><area href="/map"><a href="/x">x</a>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "non http schemes dropped",
			body: `<a href="mailto:hi@monzo.com">m</a><a href="tel:+44">t</a>` +
				`<a href="javascript:void(0)">j</a><a href="data:text/plain,hi">d</a><a href="/x">x</a>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "unparseable href dropped without failing the page",
			body: `<a href="http://[::1">bad</a><a href="/x">x</a>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "duplicates collapsed in document order",
			body: `<a href="/b">b</a><a href="/a">a</a><a href="/b">b again</a><a href="/a#team">a fragment</a>`,
			want: []string{"https://crawlme.monzo.com/b", "https://crawlme.monzo.com/a"},
		},
		{
			name: "differing case in host collapses",
			body: `<a href="https://Crawlme.Monzo.com/x">x</a><a href="https://crawlme.monzo.com/x">x</a>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "malformed html still yields links",
			body: `<html><body><p>text <a href="/x">x<div><a href="/y">y</b></body>`,
			want: []string{"https://crawlme.monzo.com/x", "https://crawlme.monzo.com/y"},
		},
		{
			name: "nested anchors deep in the tree",
			body: `<div><ul><li><span><a href="/x">x</a></span></li></ul></div>`,
			want: []string{"https://crawlme.monzo.com/x"},
		},
		{
			name: "empty document",
			body: ``,
			want: nil,
		},
		{
			name: "no links",
			body: `<html><body><p>nothing here</p></body></html>`,
			want: nil,
		},
		{
			name: "self link",
			base: "https://crawlme.monzo.com/a",
			body: `<a href="">self</a><a href="/a">also self</a>`,
			want: []string{"https://crawlme.monzo.com/a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := tt.base
			if raw == "" {
				raw = base
			}

			got, err := Extract(mustParse(t, raw), strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("Extract: unexpected error %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("Extract = %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("Extract = %q, want %q", got, tt.want)
				}
			}
		})
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestExtractReadError(t *testing.T) {
	want := errors.New("boom")

	got, err := Extract(mustParse(t, "https://crawlme.monzo.com/"), failingReader{err: want})
	if !errors.Is(err, want) {
		t.Fatalf("Extract error = %v, want %v", err, want)
	}
	if got != nil {
		t.Errorf("Extract links = %q, want nil", got)
	}
}
