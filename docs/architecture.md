# Architecture

The spec says it cares less about features than about "how your program is structured: the
trade-offs you've made, what behaviour the program exhibits, and your use of concurrency,
test coverage". This document is therefore mostly about *why*, not *what*.

## 1. Shape of the solution

The crawler is a breadth-first traversal that processes **one depth level at a time**. Each
level ("wave") is fetched concurrently under a bounded `errgroup`; the main goroutine owns
the frontier and does all fan-out.

That single choice determines most of what follows: it removes the need for channels, makes
deadlock structurally impossible, makes termination trivial, gives `--max-depth` for free,
and creates the natural boundary at which output can be sorted and still stream.

## 2. Packages

```
cmd/crawler/        entry point; maps an error to an exit code
internal/app/       flag parsing, validation, wiring
internal/crawl/     BFS engine, visited set, limits; defines Page and Reporter
internal/fetch/     HTTP client: robots.txt, rate limit, retries, timeout, gates
internal/link/      URL normalisation, same-host predicate, <a href> extraction
internal/report/    text Reporter implementation
```

Dependencies point one way and form no cycle:

```
cmd ──► app ─┬─► crawl ─┬─► fetch
             │          └─► link
             └─► report ───► crawl        (report implements crawl.Reporter)
```

**`main` holds no decisions.** Nothing in `package main` is reachable from a test, so
everything that could be wrong lives one package down: flag parsing and validation and the
construction of the fetcher, reporter and crawler are all in `app`, where ordinary unit tests
reach them. `main` is reduced to calling `app.Run` and turning an error into an exit code —
the one thing tests cannot cover is also the one thing with nothing to get wrong.

`app` is consequently the only package that knows how the pieces fit together. `crawl` never
imports `report`: it depends on the `Reporter` interface it defines, and `app` injects the
implementation. `link` performs no I/O at all, so it is exhaustively testable with plain
table tests and no fakes — which matters, because URL handling is where the fiddly edge cases
live.

## 3. Core types

```go
package crawl

type Page struct {
    URL         string
    RedirectURL string
    Links       []string
    Err         error
}
```

`URL` is the URL taken from the frontier; `RedirectURL` is the normalised URL that answered,
empty unless it differs. Both are marked visited, so the target of a redirect is never
fetched again under its own name, and both are printed (requirements §5).

`Page` is a batch-result type: each page is an independent unit of work whose failure is
**data to be reported**, not control flow. This is why the error lives in the struct rather
than being returned — `errgroup.Wait` surfaces only the *first* error, and we need all of
them, attributed to their pages.

The invariant `Err != nil` implies `Links == nil` and an empty `RedirectURL` is documented on
the type and held by convention. Splitting into separate `Page` and `Failure` types would
make it structural; that was considered and rejected as not worth a second type and a second
sort for a project this size.

```go
package fetch

type Fetcher interface {
    Fetch(ctx context.Context, url string) (html string, finalURL string, err error)
}
```

An interface with one method, existing for one reason: the crawl engine is then tested
against an in-memory fake with no network, no ports and no timing. `finalURL` is returned
separately because redirects mean the URL fetched is not necessarily the URL that answered,
and it is the *final* URL that decides subdomain membership and resolves the page's relative
links. The body is a value rather than an `io.ReadCloser` because `goquery` parses the whole
document into a tree anyway, so a reader streams nothing it does not already buffer, while
returning it keeps close and timeout discipline inside `fetch` where no caller can breach it
— and reduces the fake to a `map[string]string`. The cost is that `fetch` owns a size bound
(requirements §2.4) rather than reading whatever arrives.

`fetch` returns sentinel errors wrapped with `%w` — `ErrBadStatus`, `ErrNotHTML`,
`ErrDisallowed`, plus whatever the transport yields — so `errors.Is` works for a caller that
needs to branch. No concrete error type is defined, because nothing needs one:
[resilience.md](resilience.md) explains why the retry policy did not turn out to be the caller
that forces one.

```go
package crawl

type Reporter interface {
    Report(depth int, pages []Page)
}
```

Called once per completed wave, with the wave already sorted. This keeps every formatting
decision out of the engine, and lets the engine's tests assert on wave composition with a
recording fake instead of parsing text.

```go
package app

func Run(ctx context.Context, args []string, out io.Writer) error
```

`args` and the output writer are parameters rather than `os.Args` and `os.Stdout`, and flags
are parsed with a `flag.NewFlagSet` rather than the package-global `flag`. That is the whole
reason `Run` is testable: a test supplies an argument slice and a `bytes.Buffer` and gets back
an error and some output, with no process, no global state and no build step.

`Run` returns an `error` rather than an exit code, so exit-code policy and stderr stay in
`main` where they belong. `main` is then:

```go
func main() {
    err := app.Run(context.Background(), os.Args[1:], os.Stdout)
    if err != nil {
        fmt.Fprintln(os.Stderr, err)
        os.Exit(1)
    }
}
```

## 4. Concurrency

```go
frontier := []string{start}

for depth := 0; len(frontier) > 0 && c.withinDepth(depth); depth++ {
    g := new(errgroup.Group)
    g.SetLimit(c.concurrency)

    wave := make([]Page, len(frontier))
    for i, u := range frontier {
        g.Go(func() error {
            wave[i] = c.fetchPage(ctx, u)
            return nil
        })
    }
    g.Wait()

    for _, p := range wave {
        if p.RedirectURL != "" {
            c.visited[p.RedirectURL] = struct{}{}
        }
    }
    var next []string
    for _, p := range wave {
        next = append(next, c.claimUnseen(p.Links)...)
    }
    slices.Sort(next)

    c.reporter.Report(depth, wave)
    frontier = next
}
```

Why this shape:

**It cannot deadlock.** `g.Go` blocks once `SetLimit` is reached. Here every `g.Go` call is
made by the main goroutine, which holds no slot, so a blocked call is always waiting on work
that is genuinely running. The obvious alternative — recursive fan-out, where each page's
goroutine spawns its children — deadlocks under `SetLimit`: a parent holding a slot blocks
waiting for a slot that only its own children could free. Recursion without `SetLimit` avoids
that but leaves concurrency unbounded, which is not acceptable against a real site.

**Termination is a loop condition.** The crawl ends when a wave discovers nothing new. There
is no in-flight counter and no `sync.Cond`. A long-lived worker pool over a shared queue
would need both — "all workers idle *and* queue empty" is the subtlest code such a design
forces on you, and it buys throughput we do not need.

**`--max-depth` is the loop counter.** No extra state; `withinDepth` is the one-line guard
that also encodes `-1` as unlimited (see requirements §4), so `0` legitimately means "the
start page only".

**Wave boundaries make the output work.** See §6.

**Workers share nothing, so there is no lock.** Each writes one `wave[i]` it alone owns —
distinct slice elements are distinct memory locations, and the slice header is fixed by
`make` before the first `g.Go`. `visited` and `claimed` are then touched only by the main
goroutine, in the two passes after `Wait`, which is what lets the whole engine run without a
mutex at any concurrency. Splitting the passes also makes redirects deterministic: every
`RedirectURL` in a wave is marked before anything in that wave is claimed, so a page that one
result redirects to and another links to is never fetched twice.

**No channels.** `errgroup` only, per the project constraint, doing exactly the two things we
would otherwise hand-roll: bounding concurrency and waiting.

### Cost

A barrier between depth levels: a wave cannot finish before its slowest page, so utilisation
dips at each level boundary. This is the design's main trade-off and it is accepted
deliberately, because removing it costs the termination-detection machinery described above
and a per-depth wait primitive that N5 rules out — it is a requirements change, not a
refactor. If it is ever worth that, the migration path is a shared frontier with long-lived
workers, keeping `Fetcher` and `Reporter` unchanged. What the barrier costs in practice is
measured in [performance.md](performance.md).

## 5. Deduplication and limits

`claimUnseen` runs on the main goroutine once the wave is in, and for each candidate link:

1. test-and-sets it against a `map[string]struct{}`,
2. drops it unless it is on the start URL's host,
3. returns only the URLs this call claimed.

The map lookup comes first because it is the cheap check and the one that usually fires — a
site's nav and footer links repeat on every page, so most candidates never need parsing.

Normalisation is not repeated here: `link.Extract` already returns normalised absolute URLs,
so the frontier, the visited set and `Page.Links` all speak the same canonical form.

Claiming at **discovery** time rather than visit time is what makes F4 hold: a URL linked
from five pages in the same wave is claimed once and enters `next` once. Deferring the check
to visit time would let duplicates into the frontier and require a second check later.

`--max-pages` is enforced inside `claimUnseen` by truncating what it returns once the cap is
reached. The limit is therefore never exceeded, rather than being detected after the fact.
The count is of URLs *claimed*, not of the visited set, because a redirect target enters the
set without costing a fetch.

## 6. Output

Each wave is buffered, sorted by URL, and handed to the `Reporter` when the wave completes.

This resolves what looks like a conflict between N3 (deterministic output) and N4 (visible
progress). Fully streaming per page is non-deterministic — goroutine completion order is
arbitrary — and would force the end-to-end test to normalise text before asserting on it.
Buffering the entire crawl is deterministic but silent until the end. Sorting at the wave
boundary gives both, and costs three lines, because the BFS shape already provides the
boundary.

It also reads better: output is grouped by depth, alphabetical within each group.

## 7. Testing

| Package | Approach |
|---|---|
| `link` | Pure functions, table-driven. Relative and protocol-relative URLs, fragments, query strings, `mailto:`/`tel:`/`javascript:`, malformed hrefs, `<base href>`, case and port handling. |
| `fetch` | `httptest` server: success, 404, non-HTML `200`, redirect (asserting `finalURL`), timeout, body closed, and the resilience behaviours listed in [resilience.md](resilience.md). |
| `crawl` | Fake `Fetcher` and recording `Reporter`. No network, no timing. Cycles, self-links, duplicate links within a wave, external links listed but not followed, both limits, a failing page mid-crawl, and concurrency provably bounded. |
| `report` | Fixed `[]Page` in, exact string out. |
| `app` | Argument slice in, buffer and error out. Missing or unparseable start URL, invalid flag values, and an unreachable start page — each asserted as a returned error, with no process spawned. |
| end-to-end | One smoke test driving `app.Run` against a multi-page `httptest` site containing cycles, external links and a failing page, asserting the exact rendered output. |

The `Fetcher` and `Reporter` interfaces exist primarily to make the `crawl` row possible: the
engine — the part with the interesting logic — is tested with zero I/O. Extracting `app` from
`main` is the same move applied to wiring: because the end-to-end test calls `Run` directly
rather than exec-ing a binary, it is fast, debuggable, needs no build step, and still covers
every line of the program except the six in `main`.

## 8. Known limitations

Owned deliberately, not overlooked:

- **Wave barrier** (§4). Accepted trade-off.
- **In-memory visited set.** Crawl size is bounded by available memory. Fine for one
  subdomain; a very large site would need an on-disk or approximate set.
- **Bot protection is only partly answered.** Browser-like headers clear the filters that
  match on `User-Agent`; TLS-fingerprint scoring and JavaScript challenges are out of reach.
  That and the rest of the politeness trade-offs are owned by
  [resilience.md](resilience.md).
- **No JavaScript rendering.** Links only exist if they are in the served HTML.
- **Depth-ordered, not discovery-ordered output.** A consequence of BFS; a page is reported
  at the shallowest depth it was reached from.
