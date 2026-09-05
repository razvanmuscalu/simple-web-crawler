package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const page = `<html><body><a href="/x">x</a></body></html>`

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

	html, finalURL, err := New(time.Second).Fetch(t.Context(), srv.URL+"/a")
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

			html, _, err := New(time.Second).Fetch(t.Context(), srv.URL+"/a")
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

			html, _, err := New(time.Second).Fetch(t.Context(), srv.URL+"/a")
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

	html, finalURL, err := New(time.Second).Fetch(t.Context(), srv.URL+"/a")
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

	_, finalURL, err := New(time.Second).Fetch(t.Context(), srv.URL+"/a")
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

	html, _, err := New(20*time.Millisecond).Fetch(t.Context(), srv.URL+"/a")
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

	html, _, err := New(20*time.Millisecond).Fetch(t.Context(), srv.URL+"/a")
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

	html, _, err := New(time.Second).Fetch(ctx, srv.URL+"/a")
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

	_, _, err := New(time.Second).Fetch(t.Context(), url+"/a")
	if err == nil {
		t.Fatal("Fetch: expected an error")
	}
	if errors.Is(err, ErrBadStatus) || errors.Is(err, ErrNotHTML) {
		t.Errorf("Fetch error = %v, want a transport error", err)
	}
}

func TestFetchUnparseableURL(t *testing.T) {
	_, _, err := New(time.Second).Fetch(t.Context(), "http://exa\x7fmple.com/")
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
	c := New(time.Second)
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
