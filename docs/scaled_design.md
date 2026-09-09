# Scaled design

Companion to [review.md](review.md), and like it **not an authoritative document** — nothing
here is built. Everything that ships is one process crawling one subdomain, and
[requirements.md](requirements.md) §6 makes persistence and resumability explicit non-goals.
This file is the whiteboard answer to "now make it crawl the web": what gives out first is
[review.md](review.md) §4, and what follows is what replaces it.

## 1. Stage one — the same program, harder

Still one machine. Removing the wave barrier is the highest-value change and is a
*requirements* change, not a refactor: it needs per-depth completion tracking while the next
depth is already running, which needs a wait primitive `N5` forbids, and the depth-grouped
sorted output of [requirements.md](requirements.md) §5 depends on the boundary existing. The
shape it becomes is a shared frontier with long-lived workers — `Fetcher` and `Reporter`
survive unchanged.

Alongside it: overlap reporting with the next wave's fetching, honour `Retry-After`, make the
`User-Agent` configurable. Before any of that, `--timeout` bounds the tail directly and is
free.

## 2. Stage two — many workers, one frontier

```mermaid
flowchart TD
    SEED["Seeds · sitemaps · recrawl due"] --> SCHED["Scheduler<br/>per-host queues, priority, budgets"]
    SCHED -->|"produce: key = host"| FRONTIER

    subgraph FRONTIER["Frontier — Kafka, partition = host"]
        direction LR
        P0[("p0<br/>host A")]
        P1[("p1<br/>host B")]
        P2[("p2<br/>host C")]
    end

    FRONTIER -->|"one consumer owns a host"| WORKERS

    subgraph WORKERS["Fetcher workers — consumer group"]
        direction LR
        W0["worker 0<br/>rate limit · retries"]
        W1["worker 1<br/>rate limit · retries"]
        W2["worker 2<br/>rate limit · retries"]
    end

    WORKERS <-->|"robots.txt · DNS"| CACHE[("Shared caches")]
    WORKERS <-->|"JS-rendered pages"| RENDER["Render farm<br/>headless browsers"]
    WORKERS -->|"SET NX url — claim"| VISITED[("Visited set<br/>Redis · bloom + RocksDB shards")]
    WORKERS -->|"page records"| PAGES[("Pages topic")]
    PAGES --> SINK[("Object storage · index")]
    WORKERS -->|"newly claimed URLs"| FRONTIER
```

The cycle is the system: a worker fetches a URL, extracts its links, claims the unseen ones
against the visited set, and produces those back to the frontier. That is `internal/crawl`'s
loop with the frontier and the visited map pulled out of the process.

**Frontier — Kafka, partitioned by host.** The partition key is the load-bearing decision. One
consumer owns a host, so per-host politeness, `robots.txt` caching and HTTP connection reuse
all fall out of the partitioning instead of needing a distributed rate limiter. SQS with a
per-host lease is the same idea with less ordering.

**Visited set — Redis, `SET NX` as the test-and-set.** That preserves claim-at-discovery
semantics exactly across workers, which is what keeps a URL linked from five pages entering the
frontier once. Past one node's memory: per-shard RocksDB with a bloom filter in front. The
trade is explicit — a false positive silently drops a page, so the filter answers "definitely
new" and a hit falls through to the real store.

**Fetcher workers.** `internal/fetch` as it already is — robots, rate limit, retries, timeout,
browser headers — except the limiter is now genuinely per-host, which the partitioning hands
over for free. The *bring it in* conditions in [resilience.md](resilience.md) for `Retry-After`
and `Crawl-delay` are all met at this size.

**Render farm.** A separate service for JS-rendered pages, called only for the hosts that need
it, kept out of the crawler binary.

**Output.** `crawl.Reporter` is already the right seam: it becomes a producer writing page
records to Kafka, or newline-delimited JSON to object storage, with the text writer kept for
local runs.

**Delivery is at-least-once**, so dedup has to be idempotent — which a test-and-set already is.
A worker takes a visibility-timeout lease; if it dies the URL reappears and is re-fetched,
which is wasteful but never wrong.

**What is lost.** Depth-grouped sorted output does not survive this. Ordering moves downstream
to whatever consumes the records, and BFS depth becomes a field on a record rather than a
boundary in the program.

**What is not rewritten.** `internal/link` is pure and `internal/fetch` is a property of a
single request — both port unchanged. `internal/crawl` is the part that is replaced. That the
blast radius is one package is the argument for the boundaries.

## 3. Stage three — many hosts, continuously

- **Scheduling.** Per-host queues with priority and budgets, rather than one flat frontier.
- **Freshness.** Recrawl intervals driven by observed change rate, with `ETag` /
  `If-Modified-Since` so an unchanged page costs a `304`.
- **Seeding.** Sitemaps alongside link discovery.
- **Politeness.** Shared `robots.txt` and DNS caches across workers, and `Crawl-delay` honoured
  — `temoto` already exposes `Group.CrawlDelay`, so it is a few lines once one limiter no
  longer serves the whole crawl.
- **Dedup.** Content-hash and `rel=canonical`, so session IDs and tracking parameters do not
  multiply the frontier.
- **Spider traps.** Path-depth caps, per-host page budgets, and detection of calendar-style
  infinite parameter spaces.

## 4. Operability

The gap today is visibility, not control: `--rate`, `--timeout`, `--max-pages` and
`--max-depth` are already the operator levers, but the program emits nothing but its output.
Table stakes at scale would be structured logs, metrics (fetch latency histogram, status-code
distribution, frontier depth, claim rate, robots denials, retry rate), tracing across the queue
hop, and backpressure from the output sink back to the frontier so a slow consumer throttles
fetching rather than growing a buffer.

## 5. What I would still not build

Not a general-purpose crawling framework — the brief prohibits using one, and building one
would repeat the mistake at a different level. Not JS rendering inside the crawler binary. Not
a distributed rate limiter while hosts can be partition-sharded to give the same guarantee for
free. The house rule holds at every size: no abstraction until there is a second caller.
