# Requirements

Derived from [spec.md](spec.md). Each requirement is written to be testable; the task that
delivers it is named in [tasks.md](tasks.md).

## 1. Functional

| ID | Requirement |
|---|---|
| F1 | Given a starting URL, the crawler visits every page reachable from it on the same subdomain. |
| F2 | For each visited page it prints the page URL and **all** links found on that page — internal and external alike. |
| F3 | Only same-subdomain links are followed. External links are reported but never fetched. |
| F4 | Each page is fetched at most once, however many pages link to it. |
| F5 | Link cycles do not cause the crawl to loop or repeat work. |
| F6 | A page that cannot be fetched is reported with its error; the crawl continues. |
| F7 | The crawl terminates on every input, including cyclic and self-linking sites. |

## 2. Scope rules

These define the behaviour the program exhibits. They are decisions, not accidents, and the
tests assert them directly.

### 2.1 Subdomain membership

- Same-subdomain means an **exact host match**, compared case-insensitively, **with the port
  included** in the comparison.
- Starting at `https://crawlme.monzo.com/`, none of `monzo.com`, `www.monzo.com`,
  `community.monzo.com` or `facebook.com` are crawled.
- Scheme is **not** part of the comparison: from an `https://` start URL, an `http://` link
  to the same host is in scope.

### 2.2 Link discovery

- Only `<a href>` is followed. `<link>`, `<script>`, `<img>`, `<iframe>`, form actions and
  URLs constructed by JavaScript are ignored.
- `<base href>`, when present, is the base for resolving relative URLs on that page.
- Non-HTTP schemes (`mailto:`, `tel:`, `javascript:`, `data:`) are discarded entirely — they
  are neither reported nor followed.
- An `href` that cannot be parsed is discarded rather than failing the page.
- Duplicate links on a page are collapsed: each distinct URL is reported once, in the
  order it first appears in the document.

### 2.3 URL normalisation

Applied before deduplication and before the subdomain check:

- Relative URLs are resolved against the page's base URL.
- The fragment is dropped: `/a#top` and `/a` are the same page.
- Scheme and host are lowercased. The path is left as-is (paths are case-sensitive).
- An empty path becomes `/`.
- Query strings are **kept**: `/list?page=2` is a distinct page from `/list`.
- Default ports are dropped (`:80` for http, `:443` for https).

### 2.4 Fetching

- `GET` only.
- Only `2xx` responses with a `text/html` content type are parsed for links.
- Redirects are followed by the standard library client. The **final** URL determines
  subdomain membership and resolves the page's relative links; a redirect off the subdomain
  yields no links. Both the requested and the final URL are recorded as visited, so the
  target is never fetched again under its own name, and both are printed (§5).
- A response body is read up to 8 MiB and truncated beyond that; the links found in what was
  read are still reported.
- A `404`, a `200` that is not HTML, and a connection failure are all failures (F6):
  anything attempted that yields no links.

## 3. Non-functional

| ID | Requirement |
|---|---|
| N1 | Concurrent requests are bounded by a configurable limit and never exceed it. |
| N2 | Every request has a timeout; a hanging server cannot stall the crawl indefinitely. |
| N3 | Output is deterministic for a given site, independent of goroutine scheduling. |
| N4 | Progress is visible during the crawl rather than only at the end. |
| N5 | Concurrency uses `sync` and `errgroup`; no channels, `select`, `sync.Cond` or raw `go` statements. |
| N6 | No crawling framework is used (the spec prohibits scrapy, go-colly and equivalents). An HTML parsing library is permitted. |
| N7 | Full unit-test coverage of every package, plus one end-to-end smoke test. |

## 4. Command-line interface

```
crawler [flags] <start-url>
```

| Flag | Default | Meaning |
|---|---|---|
| `--concurrency` | 8 | Maximum simultaneous in-flight requests. |
| `--max-depth` | `-1` | Maximum link depth from the start URL. Depth 0 is the start page, so `0` crawls the start page only; `-1` means unlimited. |
| `--max-pages` | `-1` | Maximum pages fetched; the cap is never exceeded. `-1` means unlimited. |
| `--timeout` | 10s | Per-request timeout. |

Exit codes:

- `0` — the crawl ran, whether or not individual pages failed.
- non-zero — the start URL is missing or unparseable, or a flag value is invalid. A start
  page that cannot be fetched is an ordinary reported failure (F6), not an exit code.

## 5. Output

Pages are emitted grouped by depth. Within a depth, pages are sorted by URL, which is what
makes N3 and N4 hold simultaneously (see [architecture.md](architecture.md)).

```
https://crawlme.monzo.com/
  https://crawlme.monzo.com/about
  https://crawlme.monzo.com/blog
  https://facebook.com/monzo

https://crawlme.monzo.com/about
  https://crawlme.monzo.com/

  ERROR https://crawlme.monzo.com/missing: unexpected status 404
```

A page that redirected names both URLs, as
`https://crawlme.monzo.com/old -> https://crawlme.monzo.com/new`.

## 6. Non-goals

Deliberately excluded to keep the design small. Each is recorded as a follow-up in
[tasks.md](tasks.md) with a note on where it would attach.

- `robots.txt` compliance
- Politeness delay / per-host rate limiting
- Retries with backoff
- Sitemap or other structured output formats
- Persistence, resumability, or a crawl database
- JavaScript rendering
