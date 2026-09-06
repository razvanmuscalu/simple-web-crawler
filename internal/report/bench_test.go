package report

import (
	"fmt"
	"io"
	"testing"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
)

func benchWave(pages, links int) []crawl.Page {
	wave := make([]crawl.Page, pages)

	for i := range wave {
		ls := make([]string, links)
		for j := range ls {
			ls[j] = fmt.Sprintf("https://crawlme.monzo.com/p/%d/c/%d", i, j)
		}
		wave[i] = crawl.Page{
			URL:   fmt.Sprintf("https://crawlme.monzo.com/p/%d", i),
			Links: ls,
		}
	}

	return wave
}

// BenchmarkReport renders one wide wave, the case the CLI slows down on.
func BenchmarkReport(b *testing.B) {
	wave := benchWave(1000, 50)

	var size int
	for _, p := range wave {
		size += len(p.URL) + 2
		for _, l := range p.Links {
			size += len(l) + 3
		}
	}

	w := New(io.Discard)

	b.SetBytes(int64(size))
	b.ReportAllocs()
	for b.Loop() {
		w.Report(0, wave)
	}
}
