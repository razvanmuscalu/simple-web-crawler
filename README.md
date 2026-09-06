# simple-web-crawler

## Author's Note

This project was done with the use of Claude Code, but everything in every commit has been planned and reviewed by myself.

I spent about 2h15m on planning the project and delivering an initial working MVP. The output of this phase is what's documented under [docs/architecture.md](docs/architecture.md), implemented step-by-ste as documented under [docs/tasks.md](docs/tasks.md).

Then I spend another 30-45m on a performance round, documented under [docs/performance.md](docs/performance.md) and another 15-30m on a resilience round, documented under [docs/resilience.md](docs/resilience.md).

The project has full unit test coverage and some benchmark coverage as well.

## Overview

Given a start URL, visits every page on the same subdomain and prints each page with the
links found on it. Written for the take-home brief in [docs/spec.md](docs/spec.md).

## Build and run

```
make build
./bin/crawler https://crawlme.monzo.com/
```

Or without building: `go run ./cmd/crawler https://crawlme.monzo.com/`.

```
crawler [flags] <start-url>
```

| Flag | Default | Meaning |
|---|---|---|
| `--concurrency` | 8 | Maximum simultaneous in-flight requests. |
| `--max-depth` | `-1` | Maximum link depth. Depth 0 is the start page; `-1` is unlimited. |
| `--max-pages` | `-1` | Maximum pages fetched; the cap is never exceeded. `-1` is unlimited. |
| `--timeout` | 10s | Per-request timeout, applied to each attempt. |
| `--rate` | 5 | Maximum requests per second; `0` is unlimited. |
| `--robots` | `true` | Obey the site's `robots.txt`. |

The exit code is 0 whether or not individual pages failed. It is non-zero only for a missing
or unusable start URL, or an invalid flag value.

## Example

```
$ ./bin/crawler --max-depth=1 --max-pages=3 https://crawlme.monzo.com/
https://crawlme.monzo.com/
  https://crawlme.monzo.com/index.html
  https://crawlme.monzo.com/about.html
  https://crawlme.monzo.com/products.html
  ...

https://crawlme.monzo.com/about.html
  https://crawlme.monzo.com/index.html
  https://crawlme.monzo.com/about.html
  ...

https://crawlme.monzo.com/index.html
  https://crawlme.monzo.com/index.html
  ...
```

Pages arrive grouped by depth and sorted by URL within a depth, so the output is deterministic
yet still appears as the crawl progresses. Every link found is printed, external ones included;
only same-subdomain links are followed. A page that could not be fetched is printed as a single
line and the crawl carries on:

```
  ERROR https://crawlme.monzo.com/missing: unexpected status 404
  ERROR https://crawlme.monzo.com/private: disallowed by robots.txt
```

The crawler is polite by default: it obeys `robots.txt`, caps itself at `--rate` requests per
second, retries a transient failure up to three attempts, and identifies itself with
browser-like headers, without which a good share of real sites answer `403`.

A page that redirected names both URLs, as `.../old -> .../new`.

## Design

A breadth-first traversal that processes one depth level at a time. Each level is fetched
concurrently under a bounded `errgroup`, and the main goroutine owns the frontier and does all
the fan-out — which is why there are no channels, no deadlocks, and no termination-detection
machinery. The packages are:

```
cmd/crawler/        entry point; maps an error to an exit code
internal/app/       flag parsing, validation, wiring
internal/crawl/     BFS engine, visited set, limits; defines Page and Reporter
internal/fetch/     HTTP client: robots.txt, rate limit, retries, timeout, gates
internal/link/      URL normalisation, same-host predicate, <a href> extraction
internal/report/    text Reporter implementation
```

[docs/architecture.md](docs/architecture.md) explains why, including the trade-offs taken and
the limitations owned. [docs/performance.md](docs/performance.md) records what was measured, and
[docs/resilience.md](docs/resilience.md) what the crawler does to survive a real site. [docs/requirements.md](docs/requirements.md) states the behaviour the
program exhibits, [docs/tasks.md](docs/tasks.md) the delivery breakdown and the deliberate
scope cuts, and [docs/performance.md](docs/performance.md) what the benchmarks measured and
what was left undone.

## Tests

```
make lint test
```

Every package is unit tested with no network: `link` is pure and table-driven, `fetch` runs
against `httptest`, and the engine is tested against an in-memory fake `Fetcher` and a
recording `Reporter`. One end-to-end smoke test (`make e2e`) drives `app.Run` against a real
server and asserts the exact rendered output. `make bench` runs the benchmarks behind
[docs/performance.md](docs/performance.md).
