// Package report renders completed depth levels as text.
package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
)

// Writer renders each wave to an io.Writer. Named Writer rather than Reporter so that
// report.Reporter does not stutter; it is crawl.Reporter that it implements.
type Writer struct{ out io.Writer }

var _ crawl.Reporter = (*Writer)(nil)

// New returns a Writer rendering to out.
func New(out io.Writer) *Writer {
	return &Writer{out: out}
}

// Report writes one block per page, each followed by a blank line: the page URL, then its
// links indented, or a single indented ERROR line for a page that could not be fetched. The
// depth is not rendered — the order the waves arrive in already groups the output.
func (w *Writer) Report(_ int, pages []crawl.Page) {
	var b strings.Builder

	for _, p := range pages {
		if p.Err != nil {
			fmt.Fprintf(&b, "  ERROR %s: %v\n\n", p.URL, p.Err)
			continue
		}

		if p.RedirectURL != "" {
			fmt.Fprintf(&b, "%s -> %s\n", p.URL, p.RedirectURL)
		} else {
			fmt.Fprintf(&b, "%s\n", p.URL)
		}
		for _, l := range p.Links {
			fmt.Fprintf(&b, "  %s\n", l)
		}
		b.WriteString("\n")
	}

	_, _ = io.WriteString(w.out, b.String())
}
