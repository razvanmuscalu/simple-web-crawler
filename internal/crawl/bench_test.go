package crawl

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// benchFetcher serves a generated site without locking or recording, so a benchmark
// measures the engine rather than the fake.
type benchFetcher struct{ pages map[string]string }

func (f *benchFetcher) Fetch(_ context.Context, u string) (string, string, error) {
	html, ok := f.pages[u]
	if !ok {
		return "", "", errNoSuchPage
	}
	return html, u, nil
}

type nopReporter struct{}

func (nopReporter) Report(int, []Page) {}

// benchSite generates n interlinked pages. Every page repeats the same 20-link nav block,
// which is what gives the visited set a realistic hit rate — on a real site most links on
// most pages have already been claimed.
func benchSite(n, fanout int) map[string]string {
	pages := make(map[string]string, n+1)

	for i := range n {
		var b strings.Builder

		b.WriteString("<html><body><nav>")
		for j := 0; j < 20 && j < n; j++ {
			fmt.Fprintf(&b, `<a href="/p/%d">nav</a>`, j)
		}
		b.WriteString("</nav><main>")
		for j := 1; j <= fanout; j++ {
			fmt.Fprintf(&b, `<a href="/p/%d">link</a>`, (i*fanout+j)%n)
		}
		for j := range 5 {
			fmt.Fprintf(&b, `<a href="https://example.com/%d/%d">ext</a>`, i, j)
		}
		b.WriteString("</main></body></html>")

		pages[fmt.Sprintf("%s/p/%d", host, i)] = b.String()
	}
	pages[host+"/"] = pages[host+"/p/0"]

	return pages
}

func BenchmarkCrawl(b *testing.B) {
	f := &benchFetcher{pages: benchSite(2000, 20)}
	cfg := Config{Concurrency: 8, MaxDepth: -1, MaxPages: -1}

	b.ReportAllocs()
	for b.Loop() {
		if err := New(f, nopReporter{}, cfg).Crawl(context.Background(), host+"/"); err != nil {
			b.Fatal(err)
		}
	}
}
