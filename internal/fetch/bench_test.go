package fetch

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// BenchmarkFetch reports conns/op as well as time and allocations. A crawler talks to one
// host, so the number of TCP connections N fetches cost is the number that matters: one per
// fetch means every request paid for a fresh handshake.
func BenchmarkFetch(b *testing.B) {
	body := strings.Repeat(`<a href="/p">link</a>`, 500)

	var conns atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	// The limiter and robots are off deliberately: with them on this measures the rate limit
	// rather than the fetch, and the extra robots.txt connection corrupts conns/op.
	c := New(Config{Timeout: 5 * time.Second})

	b.SetParallelism(max(1, 8/runtime.GOMAXPROCS(0)))
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, _, err := c.Fetch(context.Background(), srv.URL); err != nil {
				b.Error(err)
			}
		}
	})

	b.ReportMetric(float64(conns.Load())/float64(b.N), "conns/op")
}
