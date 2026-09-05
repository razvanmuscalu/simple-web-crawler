package report

import (
	"bytes"
	"errors"
	"testing"

	"github.com/razvanmuscalu/simple-web-crawler/internal/crawl"
)

const host = "https://crawlme.monzo.com"

var errBadStatus = errors.New("unexpected status 404")

func TestReport(t *testing.T) {
	tests := []struct {
		name  string
		pages []crawl.Page
		want  string
	}{
		{
			name:  "empty wave writes nothing",
			pages: nil,
			want:  "",
		},
		{
			name:  "page with links",
			pages: []crawl.Page{{URL: host + "/", Links: []string{host + "/about", "https://facebook.com/monzo"}}},
			want: host + "/\n" +
				"  " + host + "/about\n" +
				"  https://facebook.com/monzo\n" +
				"\n",
		},
		{
			name:  "page without links",
			pages: []crawl.Page{{URL: host + "/dead-end"}},
			want:  host + "/dead-end\n\n",
		},
		{
			name:  "redirected page names both urls",
			pages: []crawl.Page{{URL: host + "/old", RedirectURL: host + "/new", Links: []string{host + "/"}}},
			want: host + "/old -> " + host + "/new\n" +
				"  " + host + "/\n" +
				"\n",
		},
		{
			name:  "failed page",
			pages: []crawl.Page{{URL: host + "/missing", Err: errBadStatus}},
			want:  "  ERROR " + host + "/missing: unexpected status 404\n\n",
		},
		{
			name: "mixed wave keeps the order it was given",
			pages: []crawl.Page{
				{URL: host + "/about", Links: []string{host + "/"}},
				{URL: host + "/missing", Err: errBadStatus},
				{URL: host + "/zoo"},
			},
			want: host + "/about\n" +
				"  " + host + "/\n" +
				"\n" +
				"  ERROR " + host + "/missing: unexpected status 404\n" +
				"\n" +
				host + "/zoo\n" +
				"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			New(&buf).Report(0, tt.pages)

			if got := buf.String(); got != tt.want {
				t.Errorf("Report(%d pages) = %q, want %q", len(tt.pages), got, tt.want)
			}
		})
	}
}

func TestReportAppendsSuccessiveWaves(t *testing.T) {
	var buf bytes.Buffer
	w := New(&buf)

	w.Report(0, []crawl.Page{{URL: host + "/", Links: []string{host + "/a"}}})
	w.Report(1, []crawl.Page{{URL: host + "/a"}})

	want := host + "/\n" +
		"  " + host + "/a\n" +
		"\n" +
		host + "/a\n" +
		"\n"
	if got := buf.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}
