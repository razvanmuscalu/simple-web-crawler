# Review

Notes for the follow-up conversation. **Not an authoritative document** —
[architecture.md](architecture.md), [performance.md](performance.md) and
[resilience.md](resilience.md) own the decisions and the numbers, and this file does not
re-argue them. It reorganises them by the question that gets asked. The one topic no other
document owns — what this becomes if it has to scale — is
[scaled_design.md](scaled_design.md).

## 0. The two-minute version

Breadth-first, **one depth level at a time**. Each level — a "wave" — is fetched concurrently
under a bounded `errgroup`; the main goroutine owns the frontier and does all the fan-out.

That single structural choice pays for most of the rest. It removes channels, makes deadlock
impossible rather than merely absent, turns termination into a loop condition, gives
`--max-depth` for free as the loop counter, and creates the boundary at which output can be
sorted and still stream.

Six packages, dependencies pointing one way, and `main` holds no decisions — flag parsing,
validation and wiring all live in `app`, where tests reach them. Two interfaces, `Fetcher` and
`Reporter`, both of which exist to make the engine testable with no network at all.

## 1. Justifying the choices

**Why waves rather than a long-lived worker pool over a shared queue?**
Because the wave boundary buys four things at once — no deadlock, termination as a loop
condition, `--max-depth` for free, and the sort point that makes output deterministic *and*
progressive. A pool needs an in-flight counter and an "all workers idle *and* queue empty"
predicate, which is the subtlest code such a design forces on you, for throughput this crawl
does not need. *Cost:* the barrier — 0.7% idle under uniform latency, 29% under a fat tail.
*If pushed:* the migration path is a shared frontier with long-lived workers, and `Fetcher`
and `Reporter` do not change. See [architecture.md](architecture.md) §4.

**Why no channels?**
It is a project constraint (`N5`), but the honest answer is that the wave design is what makes
obeying it cheap. There is nothing to pass between goroutines: each worker writes one slice
element it alone owns, and the main goroutine reads all of them after `Wait`. A channel here
would be a queue with one producer and one consumer separated by a barrier.

**Why does the error live inside `Page` rather than being returned?**
`errgroup.Wait` surfaces only the *first* error, and F6 needs all of them, each attributed to
its page. A failed fetch is data to be reported, not control flow. *If pushed:* splitting into
`Page` and `Failure` types would make the `Err != nil ⇒ no links` invariant structural rather
than documented; rejected as a second type and a second sort for a project this size.

**Why does `app` exist — why is `main` six lines?**
Nothing in `package main` is reachable from a test. Everything that could be wrong therefore
lives one package down. `Run(ctx, args, out)` takes an argument slice and a writer rather than
reading `os.Args` and `os.Stdout`, and parses with a `flag.NewFlagSet` rather than the package
global — which is the whole reason the end-to-end test can call it directly instead of
exec-ing a binary. What is left in `main` is the one thing tests cannot cover and also the one
thing with nothing to get wrong.

**Why only two interfaces?**
Both buy a real seam. `Fetcher` lets the engine — the part with the interesting logic — be
tested against a `map[string]string` with no network, no ports and no timing. `Reporter` keeps
every formatting decision out of the engine and lets its tests assert on wave composition
rather than parse text. Nothing else in the codebase is behind an interface, because nothing
else has a second implementation or a testability problem.

**Why is `robots.txt` enforced in `fetch` rather than in `claimUnseen`?**
The obvious home was beside the host check in the engine, which would keep disallowed URLs out
of the frontier entirely. Siting it in `fetch` costs a claimed slot for a URL that is never
requested, and buys two things: `crawl` goes on knowing only about `Fetcher`, and the refusal
is *reported* — `ERROR …: disallowed by robots.txt` — rather than vanishing from the output.
See [resilience.md](resilience.md).

**Why sort per wave rather than stream per page or buffer the whole crawl?**
N3 wants deterministic output and N4 wants visible progress, and they look like a conflict.
Streaming per page is non-deterministic, because goroutine completion order is arbitrary.
Buffering the crawl is deterministic but silent until the end. Sorting at the wave boundary
gives both and costs three lines, because BFS already provides the boundary.

**Why is same-subdomain an exact host match, with the port, without the scheme?**
It is the reading the brief asks for: `crawlme.monzo.com` is in scope and `monzo.com`,
`www.monzo.com` and `community.monzo.com` are not, so no suffix logic and no public-suffix
list. Port is included because a different port is a different server. Scheme is excluded
because an `http://` link to the same host from an `https://` page is the same page. All of
[requirements.md](requirements.md) §2 is written this way — decisions, asserted by tests, not
accidents.

**Why does `Fetcher` return a `string` and a separate `finalURL`?**
`goquery` parses the whole document into a tree, so an `io.ReadCloser` would stream nothing it
does not already buffer; returning the body as a value keeps close and timeout discipline
inside `fetch` where no caller can breach it, and reduces the fake to a map. The cost, owned:
`fetch` has to carry a size bound (8 MiB, truncating) rather than reading whatever arrives.
`finalURL` is separate because redirects mean the URL fetched is not the URL that answered,
and it is the final one that decides subdomain membership and resolves relative links.

**Why browser headers, and why is `Accept-Encoding` deliberately unset?**
Measured, not assumed: against `dojo.tech`, Go's default client gets `403` and a Chrome
`User-Agent` alone gets `200`. The filter matches the string, not the TLS fingerprint, which
is why no impersonation library was needed. `Accept-Encoding` is left alone because `net/http`
decompresses transparently only while it owns that header — setting it hands the parser a
compressed body and finds no links.

## 2. Mechanics worth being able to walk through

**The wave loop and the deadlock argument.** `g.Go` blocks once `SetLimit` is reached. Every
`g.Go` call here is made by the main goroutine, which holds no slot, so a blocked call is
always waiting on work that is genuinely running. The obvious alternative — recursive fan-out,
each page's goroutine spawning its children — *deadlocks* under `SetLimit`: a parent holding a
slot blocks on a slot only its own children could free. Recursion without a limit avoids that
but leaves concurrency unbounded, which is not acceptable against a real site.

**Claiming at discovery, not at visit.** `claimUnseen` runs on the main goroutine once the
wave is in, and test-and-sets each candidate against the visited map before returning it. This
is what makes F4 hold for a URL linked from five pages in the same wave — it is claimed once
and enters the frontier once. Deferring the check to visit time would let duplicates into the
frontier and need a second check later. The filter order inside it — map lookup *before*
`url.Parse` — is a measured win, not a style preference: nav and footer links repeat on every
page, so most candidates never need parsing.

**Redirects and the two-pass ordering.** After `Wait`, every `RedirectURL` in the wave is
marked visited in one pass *before* a second pass claims anything (`crawl.go:93-102`). This
fixed a real nondeterminism: a page that one result redirected to and another linked to used
to be fetched twice or once depending on which fetch finished first. Both URLs are marked
visited and both are printed, as `.../old -> .../new`.

**Why there is no mutex in the engine.** Workers write `wave[i]`, and distinct slice elements
are distinct memory locations under a slice header fixed by `make` before the first `g.Go`.
`visited` and `claimed` are touched only by the main goroutine, in the two passes after
`Wait`. The whole engine therefore runs lock-free at any concurrency. `TestCrawlHighConcurrency`
(500 pages, concurrency 64) is the test that would surface a bad concurrent write under
`-race`.

**Termination.** The crawl ends when a wave claims nothing new. The visited set only grows,
every claimed URL is added to it before it enters the frontier, and the URL space is finite —
so the frontier empties. No in-flight counter, no `sync.Cond`.

**The retry / rate-limit / timeout stack.** The limiter waits on the *caller's* context, taken
before the per-attempt timeout, so queuing does not eat a request's own budget. `result.status`
is populated before `gate` rejects the response, so `retryable` branches on a status still in
hand and never has to recover one from an error — which is why the concrete error type
[architecture.md](architecture.md) §3 expected retries to force never earned its place. A
status of `0` means no response at all, covering transport failures and the timeout; anything
the server actually answered is retried only when it says "later" (`429`, `5xx`). A `404` stays
a `404`, and a bot-protection `403` will not yield to repetition. `--robots=false` is expressed
as a nil `*robots` receiver whose `allowed` returns nil, and `robots.mu` is the only mutex in
the product code.

## 3. Alternatives considered

| Considered | Why not | What would change my mind |
|---|---|---|
| Recursive fan-out | Deadlocks under `SetLimit`; unbounded without it | Nothing — it is wrong, not just slower |
| Worker pool over a shared queue | Needs in-flight counting and idle-detection; costs the sorted depth-grouped output | Tail latency mattering more than output shape |
| Channel pipeline | `N5`; and there is nothing to pass — workers share no state | A design where stages genuinely differ in rate |
| Depth-first | No natural boundary to sort at, unbounded stack on a deep site, and `--max-depth` stops meaning anything useful | Never for this brief |
| Streaming output per page | Non-deterministic (`N3`), and would force the e2e test to normalise text | If progress mattered more than reproducibility |
| Separate `Page` / `Failure` types | A second type and a second sort to make a documented invariant structural | A third result shape appearing |
| `Fetcher` returning `[]byte` | ~3% of per-page allocation, against an interface change touching every fetch test | `slicebytetostring` above ~10% in an `alloc_space` profile |
| Robots enforced in the engine | Refusals would vanish from the output and `crawl` would learn a second concern | Crawls where a claimed-but-unfetched slot actually costs something |
| `utls` TLS-fingerprint impersonation | Curl's fingerprint is equally non-browser and passes the same filters; `utls` means owning `DialTLSContext` and the h2 handshake | A target that still `403`s with good headers |
| Headless browser for JS | A different program with a different dependency footprint | Never, inside this binary |
| go-colly / scrapy | Prohibited by the brief — the traversal has to be ours | — |

Deferred with explicit triggers rather than rejected: honouring `Retry-After`, per-host
limiters and `Crawl-delay`, a configurable `User-Agent`, overlapping reporting with the next
wave's fetching, and merging `link.Extract`'s two tree walks. Each is written up with its
*bring it in* condition in [performance.md](performance.md) and [resilience.md](resilience.md).

## 4. What breaks first, in order

Everything above is scoped to one process crawling one subdomain, and
[requirements.md](requirements.md) §6 makes persistence and resumability explicit non-goals.
In the order they would actually bite:

1. **The wave barrier, under tail latency.** Already measured: it idles 0.7% of the crawl with
   uniform latency, but **29% at `--concurrency 8` and 69% at 32** once 12 pages in 5000 take
   three seconds. Extra workers buy nothing, because the floor is the sum of each wave's
   slowest page. This is the first thing that bites, and it bites on a single machine.
2. **The in-memory visited set.** One string per URL. Retention is clean — the visited set, the
   frontier and `Page.Links` share the same string values rather than copies — but it grows
   monotonically with the crawl. Fine for one subdomain; not for a corpus.
3. **Single-process throughput.** One machine's sockets and CPU, where `Extract` is 85% of all
   allocation because `x/net/html` allocates a fresh string per text node and attribute.
4. **No resumability.** A crash loses the crawl entirely.

What the program becomes if that stops being acceptable is [scaled_design.md](scaled_design.md).

## 5. Weak spots — worth raising before being asked

- **The wave barrier under tail latency.** The known cost, with a number, and the first thing
  I would change.
- **The visited set is in memory.** Crawl size is bounded by RAM; `--max-depth` and
  `--max-pages` are the levers until it is a different program.
- **No JavaScript rendering.** A link exists only if it is in the served HTML.
- **Only `<a href>`.** No `<link>`, no sitemap, no form actions, nothing JS constructs.
- **Bot protection is answered at the header layer only.** TLS-fingerprint scoring and JS
  challenges are out of reach, and known to be.
- **Output is depth-ordered, not discovery-ordered.** A consequence of BFS: a page is reported
  at the shallowest depth it was reached from.
