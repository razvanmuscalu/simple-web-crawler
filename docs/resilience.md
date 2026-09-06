# Resilience

One round, September 2026, on what the crawler needed to survive a real public site rather
than an `httptest` one. This document owns those trade-offs;
[architecture.md](architecture.md) owns the design they sit inside and
[performance.md](performance.md) owns the numbers.

All of it lives in `internal/fetch`. Each concern is a property of a single request rather
than of the traversal, so `crawl`, `link` and `report` are untouched.

## What was fixed

**Request identity.** The crawler sent no `User-Agent`, so Go's default reached the server and
a good share of real sites answered `403` before any HTML arrived. Requests now carry the
headers a browser sends. Measured against `https://dojo.tech/`: the default Go client gets
`403`, and a Chrome `User-Agent` alone gets `200` — its filter matches the string, not the TLS
fingerprint, which is why no impersonation library was needed. `Accept-Encoding` is
deliberately left unset, because `net/http` decompresses transparently only while it owns that
header.

**`robots.txt`.** Fetched once per host, cached, and consulted before every request;
`github.com/temoto/robotstxt`. A refused URL returns a new sentinel `ErrDisallowed` without a
request being made.

**Rate limiting.** `--rate` requests per second, bursting up to `--concurrency` so a wave can
still leave together; `golang.org/x/time/rate`. The wait is on the caller's context, taken
before the per-attempt timeout, so queuing does not eat a request's own budget.

**Retries.** Three attempts in total with exponential backoff, on transport failures,
timeouts, `429` and `5xx`; `github.com/cenkalti/backoff/v5`. Nothing else is retried — a `404`
stays a `404`, and a bot-protection `403` will not yield to repetition.

## Two decisions worth recording

**`robots.txt` is enforced in `fetch`, not in `claimUnseen`.** The obvious home was beside the
host check in the engine, which would keep disallowed URLs out of the frontier entirely. Siting
it in `fetch` instead costs a claimed slot for a URL that is never fetched, and buys two
things: `crawl` goes on knowing only about `Fetcher`, and the refusal is *reported* —
`ERROR …: disallowed by robots.txt` — rather than vanishing from the output.

**Retrying inside `fetch` meant no concrete error type.** [architecture.md](architecture.md)
§3 expected retries to be the first caller that had to branch on a sentinel, and so the point
at which a concrete error type earned its place. Because the retry loop lives inside the
package rather than in a decorator above it, the status it branches on is still in hand and
never has to be recovered from an error — so the public error surface did not change, and the
end-to-end test still asserts the same bytes.

## Deliberately not done

**TLS-fingerprint impersonation.** Go's ClientHello matches no browser and Cloudflare can
score on it. It did not need answering here — curl's fingerprint is equally non-browser and
passes the same filter — and `utls` means owning `DialTLSContext` and the HTTP/2 handshake.
*Bring it in* only against a target that still returns `403` with good headers, which is the
signal that the check has moved below the header layer.

**JavaScript challenges.** No Go library solves these; it takes a headless browser, which is a
different program with a different dependency footprint. *Bring it in* never, as part of this
crawler — the honest answer is that such a site is out of scope.

**Honouring `Retry-After`.** `backoff` already understands it via `RetryAfterError`, so the
cost is threading the header out of the response and into the retry decision. Exponential
backoff over three attempts is enough for a crawl this size. *Bring it in* if the crawler ever
runs against an API-like host that rate-limits with `429` in earnest, where guessing wastes
attempts a server was willing to schedule.

**Per-host limiters and `Crawl-delay`.** One limiter serves the whole crawl, which is right
because a crawl is single-host by definition. `temoto` exposes `Group.CrawlDelay`, and feeding
it to `SetLimit` is a few lines. *Bring it in* alongside a crawl that legitimately spans hosts,
or the first time a site publishes a `Crawl-delay` we would be ignoring.

**A configurable `User-Agent`.** It is a constant, so there is one thing to reason about when a
site refuses us. *Bring it in* if the crawler is ever run somewhere it should identify itself
honestly — an internal site, or a crawl done with the operator's permission — since a browser
string is also what stops `robots.txt` from being able to name us.

**Retrying and rate-limiting the `robots.txt` fetch.** It bypasses both: it is one small
request per host, and a `robots.txt` that cannot be reached allows the crawl rather than
stalling it. *Bring it in* if a crawl ever spans enough hosts that these stop being one
request each.

## Cost

The eleven headers are not free: `BenchmarkFetch` moved from 94 to 136 allocations per
operation, of which the retry scaffolding is three. Connection reuse is unaffected. The number
and its context are in [performance.md](performance.md); against a real network round trip it
is invisible, and it is the price of not being answered `403`.

## Tests

`internal/fetch`, all against `httptest`: the exact headers set and `Accept-Encoding` left to
`net/http`; retry counts per status, including that a `404` is attempted once and an exhausted
retry still reports its status; the rate limiter's floor on elapsed time and its response to
cancellation; and for `robots.txt` — allow, disallow, prefix and wildcard rules, the status
semantics, one fetch per host under concurrency, and a `robots.txt` that fails leaving the
crawl allowed. The end-to-end test in `internal/app` carries a disallowed page.
