// Package report renders completed depth levels as text.
package report

import (
	"bufio"
	"fmt"
	"io"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
)

// Writer renders each wave to an io.Writer. Named Writer rather than Reporter so that
// report.Reporter does not stutter; it is crawl.Reporter that it implements.
type Writer struct{ out *bufio.Writer }

var _ crawl.Reporter = (*Writer)(nil)

// New returns a Writer rendering to out.
func New(out io.Writer) *Writer {
	return &Writer{out: bufio.NewWriter(out)}
}

// Report writes one block per page, each followed by a blank line: the page URL, then its
// links indented, or a single indented ERROR line for a page that could not be fetched. The
// depth is not rendered — the order the waves arrive in already groups the output. Output is
// buffered and flushed once per wave, so a wave still appears as soon as it completes.
func (w *Writer) Report(_ int, pages []crawl.Page) {
	for _, p := range pages {
		if p.Err != nil {
			_, _ = fmt.Fprintf(w.out, "  ERROR %s: %v\n\n", p.URL, p.Err)
			continue
		}

		_, _ = w.out.WriteString(p.URL)
		if p.RedirectURL != "" {
			_, _ = w.out.WriteString(" -> ")
			_, _ = w.out.WriteString(p.RedirectURL)
		}
		_ = w.out.WriteByte('\n')

		for _, l := range p.Links {
			_, _ = w.out.WriteString("  ")
			_, _ = w.out.WriteString(l)
			_ = w.out.WriteByte('\n')
		}
		_ = w.out.WriteByte('\n')
	}

	_ = w.out.Flush()
}
