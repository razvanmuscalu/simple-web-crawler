# Performance

One measurement round, September 2026, against a working MVP. This document owns the numbers;
[architecture.md](architecture.md) owns the design decisions they informed. Resilience work
(`robots.txt`, rate limiting, retries) was deliberately out of scope.

## How we measured

The repo had no benchmarks, so nothing could be claimed. It now has four, one per package,
behind `make bench`, and every change below was gated on a number taken before it.

- **Benchmarks**, compared with `benchstat` at `-count=8`. `BenchmarkFetch` reports a custom
  `conns/op` metric via the server's `ConnState` hook, because a single-host crawler's cost is
  dominated by whether connections are reused, and that is invisible in `ns/op`.
- **Profiles.** `-cpuprofile` and `-memprofile -sample_index=alloc_space` on the engine
  benchmark, to find where time and allocation actually went rather than where we assumed.
- **A synthetic site.** Pages generated from the path, each carrying a repeated 20-link nav
  block plus a fan-out — the nav block is what gives the visited set a realistic hit rate.
  Used both in-process by the benchmarks and, from a small standalone server, by the real
  binary.
- **Temporary per-wave instrumentation** of the crawl loop, printing wall time, ideal time
  (`Σ page latency / concurrency`) and the difference. This is what turned "the barrier might
  cost something" into a percentage. It was removed once it had answered the question.
- **End-to-end**, on a 5000-page site: wall clock to `/dev/null`, to a file and through a
  pipe; open socket count; and `GODEBUG=gctrace=1` to check whether GC cost grew over a run.

Correctness was gated the whole way: `go test -race`, and a byte-for-byte diff of the real
binary's output (11,385,963 bytes over 384,058 lines) against the pre-change binary.

## What changed

Four changes, in descending order of what they bought.

**Connection pooling** (`internal/fetch`). `&http.Client{}` uses `http.DefaultTransport`,
whose `MaxIdleConnsPerHost` is 2. A crawl is single-host by definition, so every connection
beyond the second was closed and re-dialled after each response. `New` now clones the default
transport and widens the pool.

**Filter order in `claimUnseen`** (`internal/crawl`). The expensive check ran first: every
candidate link was `url.Parse`d before the visited-set lookup that would discard it. Since a
site's nav and footer repeat on every page, most of that parsing was wasted. The two checks
were swapped — four lines, no behaviour change.

**Reporting** (`internal/report`). The whole wave was rendered into a `strings.Builder` grown
by doubling, one `fmt.Fprintf` per output line. It now writes through a `bufio.Writer` with
plain `WriteString`, keeping `Fprintf` only for the error line that needs `%v`.

**A lock-free wave** (`internal/crawl`). Workers now write `wave[i]`, which they alone own,
and the main goroutine does all claiming after `Wait`. This was taken for simplicity rather
than speed — the mutex was not contended against a network — but it also fixed an ordering
bug, since a redirect target linked from the same wave used to be re-fetched or not depending
on which fetch finished first.

## Before → after

Benchmarks, `benchstat` over 8 runs:

| Benchmark | Time | Allocated | Allocations | Connections |
|---|---|---|---|---|
| `Crawl` (2000-page site) | 95.3ms → 80.5ms (**−16%**) | 97.4 → 86.5 MiB (**−11%**) | 1.585M → 1.507M (−5%) | — |
| `Fetch` | 51.6µs → 43.9µs (**−15%**) | 54.2 → 52.6 KiB (−3%) | 101 → 94 (−7%) | **−99.7%** |
| `Report` (1000 pages × 50 links) | 8.86ms → 0.80ms (**−91%**) | 10.88 MiB → **0 B** | 51,041 → **0** | — |
| `Extract`, `Normalise` | unchanged | unchanged | unchanged | — |

`link` was not touched and is included as a control: it moved by less than noise, which is
what gives the other rows credibility.

The resilience work that followed this round re-measured `BenchmarkFetch` at 136 allocs/op
against the 94 above, with `conns/op` unchanged. All but three of those are the eleven
`Header.Set` calls that make a request look like a browser; the retry scaffolding costs the
rest. That is the price of not being answered `403`, and by the 5ms row below it is
invisible.

The real binary on the 5000-page site tells the connection story better than the
microbenchmark does, because a benchmark hammering one URL hands connections straight between
goroutines and never lets the idle cap bite:

| | Before | After |
|---|---|---|
| TCP connections for a 5000-page crawl | 4,907 | **10** |
| Wall clock, zero-latency site | 0.87s | 0.63s |
| Wall clock, 5ms-latency site | 4.02s | 3.91s |
| Output | 11,385,963 bytes | **byte-identical** |

The 5ms row is the honest one for a real crawl: once the network dominates, local savings
barely show. Connection reuse is the exception — over TLS each of those 4,897 avoided dials
was also a handshake.

## What the numbers said about the program

- **Memory is fine, and the suspect was the wrong one.** The parsed DOM dominates: `Extract`
  is 85% of all allocation, because `x/net/html` allocates a fresh string per text node and
  attribute rather than slicing the input. The `string(body)` copy in `fetch` that looks
  wasteful is about 3% of per-page allocation. Retained memory is also clean — the visited
  set, `Page.Links` and the frontier hold the *same* string values, not copies.
- **Reporting was expensive but not compounding.** In `T_report / T_fetch` the wave size
  cancels, so it is a fixed percentage tax; waves feel slower because they hold more pages.
  Measured at 4–8ms per wave against 2s of fetching before the fix.
- **GC does not degrade over a run.** `gctrace` held at 1–2% from start to finish while the
  live heap grew from 3 MB to 22 MB.
- **The wave barrier costs 0.7% — until latency has a tail.** See below.

## Deliberately not done

Each of these was measured or reasoned to a number, and left out for a stated reason.

**Removing the BFS wave barrier.** This is the one where the gain is real. With uniform
latency the barrier idles 0.7% of the crawl. With a fat tail — 12 pages of 5000 taking 3s — it
idles **29% at `--concurrency 8` and 69% at 32**, and extra workers buy nothing, because the
floor is the sum of each wave's slowest page. It is still not done, because removing it needs
per-depth completion tracking while the next depth is already running, which needs a wait
primitive that N5 forbids, and the depth-grouped sorted output in requirements §5 depends on
the boundary. *Bring it in* only as a deliberate requirements change. Before that, reach for
`--timeout`, which bounds the floor directly, and `--concurrency`, which helps up to it.

**`Fetcher` returning `[]byte` instead of `string`.** `io.ReadAll` grows by doubling and the
`string(body)` conversion then copies the whole body again. It is about 3% of per-page
allocation, against an interface change that touches every fetch test and the engine's fake.
*Bring it in* if an `alloc_space` profile ever puts `runtime.slicebytetostring` above ~10%
next to `html.Parse` — for instance if pages get much larger or link extraction gets cheaper.

**Overlapping reporting with the next wave's fetching.** The crawl does stall while a wave is
written. Redirecting output removes that stall for free, and overlapping would cost the
invariant that `Report` is only ever called from the goroutine running `Crawl`. *Bring it in*
if a fast crawl straight to a terminal ever becomes a requirement.

**Merging `link.Extract`'s two tree walks.** `base[href]` and `a[href]` are separate
traversals, and `<base>` is absent from almost every page. Merging them would make correctness
depend on `<base>` preceding every `<a>` in document order — a subtle change for a win that
`html.Parse` dwarfs.

**The double parse of the final URL** in `fetchPage`. Two `url.Parse` calls per page, against
roughly a hundred per page in `claimUnseen`. Below the noise floor.

**Bounding the visited set.** It holds one string per URL and grows with the crawl, which
[architecture.md](architecture.md) §8 already owns as a limitation. `--max-depth` and
`--max-pages` are the levers. *Bring in* an on-disk or approximate set only for a crawl that
genuinely exceeds memory — it is a different program, not an optimisation.

**GC tuning.** Nothing to fix while GC sits at 1–2%. If a much larger crawl ever changes that,
`GOGC` and `GOMEMLIMIT` are environmental and need no code.

## Reproducing

```
make bench                                    # all four benchmarks with -benchmem
go test -run=XXX -bench=BenchmarkCrawl \
    -cpuprofile=cpu.out -memprofile=mem.out ./internal/crawl/
```

To compare a change, capture `make bench` into two files and run
[`benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat) over them; single runs move
by more than most of the wins above.
