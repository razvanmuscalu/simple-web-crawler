package link

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// benchPage is a page with a 20-link nav block and fanout content links, the shape that
// makes the per-page extraction cost representative of a real site.
func benchPage(fanout int) string {
	var b strings.Builder

	b.WriteString("<html><head><title>bench</title></head><body><nav>")
	for i := range 20 {
		fmt.Fprintf(&b, `<a href="/p/%d">nav</a>`, i)
	}
	b.WriteString("</nav><main>")
	for i := range fanout {
		fmt.Fprintf(&b, `<a href="/c/%d?q=%d#frag">link</a>`, i, i)
	}
	for i := range 5 {
		fmt.Fprintf(&b, `<a href="https://example.com/%d">ext</a>`, i)
	}
	b.WriteString("</main></body></html>")

	return b.String()
}

func BenchmarkExtract(b *testing.B) {
	base, err := url.Parse("https://crawlme.monzo.com/start")
	if err != nil {
		b.Fatal(err)
	}

	for _, fanout := range []int{10, 100} {
		page := benchPage(fanout)

		b.Run(fmt.Sprintf("fanout=%d", fanout), func(b *testing.B) {
			b.SetBytes(int64(len(page)))
			b.ReportAllocs()

			for b.Loop() {
				if _, err := Extract(base, strings.NewReader(page)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkNormalise(b *testing.B) {
	base, err := url.Parse("https://crawlme.monzo.com/a/b/c")
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	for b.Loop() {
		if _, ok := Normalise(base, "../d/e?q=1#frag"); !ok {
			b.Fatal("Normalise reported failure")
		}
	}
}
