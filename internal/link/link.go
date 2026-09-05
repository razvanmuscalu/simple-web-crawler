// Package link handles URL normalisation, subdomain membership and <a href> extraction.
// It performs no I/O.
package link

import (
	"io"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Normalise resolves href against base and canonicalises the result: the fragment is
// dropped, scheme and host are lowercased, default ports are stripped, an empty path
// becomes "/", and the query is kept. It reports false for unparseable input and for
// anything that does not resolve to http or https.
func Normalise(base *url.URL, href string) (string, bool) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", false
	}

	u := base.ResolveReference(ref)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}

	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = canonicalHost(u)
	u.Fragment = ""
	u.RawFragment = ""
	if u.Path == "" {
		u.Path = "/"
	}

	return u.String(), true
}

// SameHost reports whether a and b are on the same subdomain: hosts compared
// case-insensitively with the port included. Scheme is deliberately not compared, so an
// http link from an https page is in scope.
func SameHost(a, b *url.URL) bool {
	return canonicalHost(a) == canonicalHost(b)
}

// Extract returns the normalised <a href> links of an HTML document, each distinct URL
// once, in the order it first appears. A <base href> in the document takes over from base.
// The error is non-nil only when body cannot be read.
func Extract(base *url.URL, body io.Reader) ([]string, error) {
	doc, err := goquery.NewDocumentFromReader(body)
	if err != nil {
		return nil, err
	}

	effective := base
	if href, ok := doc.Find("base[href]").First().Attr("href"); ok {
		if ref, err := url.Parse(strings.TrimSpace(href)); err == nil {
			effective = base.ResolveReference(ref)
		}
	}

	var links []string
	seen := make(map[string]struct{})
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")

		u, ok := Normalise(effective, href)
		if !ok {
			return
		}
		if _, dup := seen[u]; dup {
			return
		}
		seen[u] = struct{}{}
		links = append(links, u)
	})

	return links, nil
}

func canonicalHost(u *url.URL) string {
	host := strings.ToLower(u.Host)
	switch strings.ToLower(u.Scheme) {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return host
}
