package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const page = `<html><body><a href="/x">x</a></body></html>`

// newTestClient leaves the limiter and robots off, so a test that is not about them fetches
// exactly the one URL it asks for.
func newTestClient(timeout time.Duration) *Client {
	c := New(Config{Timeout: timeout})
	c.backoff = time.Millisecond

	return c
}

func htmlHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, page)
}

func TestFetchSuccess(t *testing.T) {
	var method string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		htmlHandler(w, r)
	}))
	defer srv.Close()

	html, finalURL, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
	if err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if html != page {
		t.Errorf("html = %q, want %q", html, page)
	}
	if want := srv.URL + "/a"; finalURL != want {
		t.Errorf("finalURL = %q, want %q", finalURL, want)
	}
	if method != http.MethodGet {
		t.Errorf("method = %q, want %q", method, http.MethodGet)
	}
}

func TestFetchStatus(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		wantHTML string
		wantErr  error
	}{
		{"ok", http.StatusOK, page, nil},
		{"created", http.StatusCreated, page, nil},
		{"no content", http.StatusNoContent, "", nil},
		{"moved without location", http.StatusMovedPermanently, "", ErrBadStatus},
		{"bad request", http.StatusBadRequest, "", ErrBadStatus},
		{"forbidden", http.StatusForbidden, "", ErrBadStatus},
		{"not found", http.StatusNotFound, "", ErrBadStatus},
		{"server error", http.StatusInternalServerError, "", ErrBadStatus},
		{"unavailable", http.StatusServiceUnavailable, "", ErrBadStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, page)
			}))
			defer srv.Close()

			html, _, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}
			if html != tt.wantHTML {
				t.Errorf("html = %q, want %q", html, tt.wantHTML)
			}
			if tt.wantErr != nil && !strings.Contains(err.Error(), strconv.Itoa(tt.status)) {
				t.Errorf("error %q does not mention status %d", err, tt.status)
			}
		})
	}
}

func TestFetchContentType(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		wantErr     error
	}{
		{"html", "text/html", nil},
		{"html with charset", "text/html; charset=utf-8", nil},
		{"uppercase", "TEXT/HTML", nil},
		{"uppercase with parameter", "Text/HTML; Charset=UTF-8", nil},
		{"plain text", "text/plain", ErrNotHTML},
		{"json", "application/json", ErrNotHTML},
		{"xhtml", "application/xhtml+xml", ErrNotHTML},
		{"prefix only", "text/htmlx", ErrNotHTML},
		{"malformed", "text/html;;", ErrNotHTML},
		{"absent", "", ErrNotHTML},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.contentType == "" {
					w.Header()["Content-Type"] = nil
				} else {
					w.Header().Set("Content-Type", tt.contentType)
				}
				_, _ = io.WriteString(w, page)
			}))
			defer srv.Close()

			html, _, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}

			want := page
			if tt.wantErr != nil {
				want = ""
			}
			if html != want {
				t.Errorf("html = %q, want %q", html, want)
			}
		})
	}
}

func TestFetchFollowsRedirectChain(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/b", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/b", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/c", http.StatusFound)
	})
	mux.HandleFunc("/c", htmlHandler)

	srv := httptest.NewServer(mux)
	defer srv.Close()

	html, finalURL, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
	if err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if html != page {
		t.Errorf("html = %q, want %q", html, page)
	}
	if want := srv.URL + "/c"; finalURL != want {
		t.Errorf("finalURL = %q, want %q", finalURL, want)
	}
}

func TestFetchRedirectOffHost(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(htmlHandler))
	defer other.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/final", http.StatusFound)
	}))
	defer srv.Close()

	_, finalURL, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
	if err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if want := other.URL + "/final"; finalURL != want {
		t.Errorf("finalURL = %q, want %q", finalURL, want)
	}
}

func TestFetchTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		htmlHandler(w, r)
	}))
	defer srv.Close()

	html, _, err := newTestClient(20*time.Millisecond).Fetch(t.Context(), srv.URL+"/a")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Fetch error = %v, want %v", err, context.DeadlineExceeded)
	}
	if html != "" {
		t.Errorf("html = %q, want empty", html)
	}
}

func TestFetchTimeoutDuringBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><body>")
		_ = http.NewResponseController(w).Flush()
		time.Sleep(200 * time.Millisecond)
	}))
	defer srv.Close()

	html, _, err := newTestClient(20*time.Millisecond).Fetch(t.Context(), srv.URL+"/a")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Fetch error = %v, want %v", err, context.DeadlineExceeded)
	}
	if html != "" {
		t.Errorf("html = %q, want empty", html)
	}
}

func TestFetchCancelledContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(htmlHandler))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	html, _, err := newTestClient(time.Second).Fetch(ctx, srv.URL+"/a")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch error = %v, want %v", err, context.Canceled)
	}
	if html != "" {
		t.Errorf("html = %q, want empty", html)
	}
}

func TestFetchUnreachableHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(htmlHandler))
	url := srv.URL
	srv.Close()

	_, _, err := newTestClient(time.Second).Fetch(t.Context(), url+"/a")
	if err == nil {
		t.Fatal("Fetch: expected an error")
	}
	if errors.Is(err, ErrBadStatus) || errors.Is(err, ErrNotHTML) {
		t.Errorf("Fetch error = %v, want a transport error", err)
	}
}

func TestFetchUnparseableURL(t *testing.T) {
	_, _, err := newTestClient(time.Second).Fetch(t.Context(), "http://exa\x7fmple.com/")
	if err == nil {
		t.Fatal("Fetch: expected an error")
	}
}

type recordingBody struct {
	io.Reader
	closed int
}

func (b *recordingBody) Close() error {
	b.closed++
	return nil
}

type stubTransport struct {
	status      int
	contentType string
	body        *recordingBody
	reqCtx      context.Context
}

func (t *stubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.reqCtx = req.Context()
	return &http.Response{
		StatusCode: t.status,
		Header:     http.Header{"Content-Type": []string{t.contentType}},
		Body:       t.body,
		Request:    req,
	}, nil
}

func stub(transport *stubTransport) *Client {
	c := newTestClient(time.Second)
	c.client.Transport = transport
	return c
}

func TestFetchClosesBody(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
	}{
		{"success", http.StatusOK, "text/html"},
		{"bad status", http.StatusNotFound, "text/html"},
		{"non html", http.StatusOK, "application/json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &stubTransport{
				status:      tt.status,
				contentType: tt.contentType,
				body:        &recordingBody{Reader: strings.NewReader(page)},
			}

			_, _, _ = stub(transport).Fetch(t.Context(), "https://crawlme.monzo.com/a")
			if got := transport.body.closed; got != 1 {
				t.Errorf("closed = %d, want 1", got)
			}
		})
	}
}

func TestFetchReleasesContext(t *testing.T) {
	transport := &stubTransport{
		status:      http.StatusOK,
		contentType: "text/html",
		body:        &recordingBody{Reader: strings.NewReader(page)},
	}

	if _, _, err := stub(transport).Fetch(t.Context(), "https://crawlme.monzo.com/a"); err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if err := transport.reqCtx.Err(); !errors.Is(err, context.Canceled) {
		t.Errorf("request context error = %v, want %v", err, context.Canceled)
	}
}

type filler struct{}

func (filler) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestFetchTruncatesLargeBody(t *testing.T) {
	transport := &stubTransport{
		status:      http.StatusOK,
		contentType: "text/html",
		body:        &recordingBody{Reader: io.LimitReader(filler{}, maxBodyBytes+1024)},
	}

	html, _, err := stub(transport).Fetch(t.Context(), "https://crawlme.monzo.com/a")
	if err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}
	if len(html) != maxBodyBytes {
		t.Errorf("len(html) = %d, want %d", len(html), maxBodyBytes)
	}
}

func TestFetchSetsBrowserHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		htmlHandler(w, r)
	}))
	defer srv.Close()

	if _, _, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a"); err != nil {
		t.Fatalf("Fetch: unexpected error %v", err)
	}

	want := map[string]string{
		"User-Agent":                userAgent,
		"Accept":                    acceptHTML,
		"Accept-Language":           "en-GB,en;q=0.9",
		"Upgrade-Insecure-Requests": "1",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Sec-Ch-Ua":                 clientHints,
		"Sec-Ch-Ua-Mobile":          "?0",
		"Sec-Ch-Ua-Platform":        `"Windows"`,
	}
	for header, value := range want {
		if got.Get(header) != value {
			t.Errorf("%s = %q, want %q", header, got.Get(header), value)
		}
	}

	// net/http sets this itself and decompresses transparently only while it owns it, so the
	// one thing that must reach the wire unset by us is the one asserted here.
	if got := got.Get("Accept-Encoding"); got != "gzip" {
		t.Errorf("Accept-Encoding = %q, want %q", got, "gzip")
	}
}

func TestFetchRetries(t *testing.T) {
	tests := []struct {
		name         string
		statuses     []int
		contentType  string
		wantAttempts int
		wantErr      error
	}{
		{"transient server error", []int{500, 500, 200}, "text/html", 3, nil},
		{"persistent server error", []int{503}, "text/html", maxAttempts, ErrBadStatus},
		{"too many requests", []int{429, 200}, "text/html", 2, nil},
		{"gateway timeout", []int{504, 200}, "text/html", 2, nil},
		{"not found", []int{404}, "text/html", 1, ErrBadStatus},
		{"forbidden", []int{403}, "text/html", 1, ErrBadStatus},
		{"non html", []int{200}, "application/json", 1, ErrNotHTML},
		{"success", []int{200}, "text/html", 1, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempts atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := int(attempts.Add(1))
				w.Header().Set("Content-Type", tt.contentType)
				w.WriteHeader(tt.statuses[min(n, len(tt.statuses))-1])
				_, _ = io.WriteString(w, page)
			}))
			defer srv.Close()

			html, _, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}
			if got := int(attempts.Load()); got != tt.wantAttempts {
				t.Errorf("attempts = %d, want %d", got, tt.wantAttempts)
			}

			want := page
			if tt.wantErr != nil {
				want = ""
			}
			if html != want {
				t.Errorf("html = %q, want %q", html, want)
			}
		})
	}
}

// TestFetchExhaustedRetriesReportTheStatus pins the property that makes a concrete error type
// unnecessary: giving up still reports what the server last said.
func TestFetchExhaustedRetriesReportTheStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, _, err := newTestClient(time.Second).Fetch(t.Context(), srv.URL+"/a")
	if !strings.Contains(err.Error(), "503") {
		t.Errorf("error %q does not mention status 503", err)
	}
}

type flakyTransport struct {
	fails    int
	attempts int
}

func (t *flakyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.attempts++
	if t.attempts <= t.fails {
		return nil, errors.New("dial failed")
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html"}},
		Body:       io.NopCloser(strings.NewReader(page)),
		Request:    req,
	}, nil
}

func TestFetchRetriesTransportErrors(t *testing.T) {
	tests := []struct {
		name         string
		fails        int
		wantAttempts int
		wantErr      bool
	}{
		{"recovers", maxAttempts - 1, maxAttempts, false},
		{"gives up", maxAttempts, maxAttempts, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &flakyTransport{fails: tt.fails}
			c := newTestClient(time.Second)
			c.client.Transport = transport

			_, _, err := c.Fetch(t.Context(), "https://crawlme.monzo.com/a")
			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Fatalf("Fetch error = %v, want an error: %v", err, tt.wantErr)
			}
			if transport.attempts != tt.wantAttempts {
				t.Errorf("attempts = %d, want %d", transport.attempts, tt.wantAttempts)
			}
		})
	}
}

func TestFetchRateLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(htmlHandler))
	defer srv.Close()

	const perSecond = 50
	c := New(Config{Timeout: time.Second, Rate: perSecond, Burst: 1})

	start := time.Now()
	for range 3 {
		if _, _, err := c.Fetch(t.Context(), srv.URL+"/a"); err != nil {
			t.Fatalf("Fetch: unexpected error %v", err)
		}
	}

	// A burst of one spends its token on the first fetch, so the other two each wait a slot.
	if want, got := 2*time.Second/perSecond, time.Since(start); got < want {
		t.Errorf("three fetches took %s, want at least %s", got, want)
	}
}

func TestFetchUnlimitedRateInstallsNoLimiter(t *testing.T) {
	if c := New(Config{Timeout: time.Second, Rate: 0}); c.limiter != nil {
		t.Error("limiter = non-nil, want nil for an unlimited rate")
	}
}

func TestFetchRateLimitHonoursCancellation(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		htmlHandler(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	c := New(Config{Timeout: time.Second, Rate: 1, Burst: 1})
	if _, _, err := c.Fetch(ctx, srv.URL+"/a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch error = %v, want %v", err, context.Canceled)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("requests = %d, want 0", got)
	}
}
