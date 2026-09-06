# CLAUDE.md

A simple web crawler in Go. Given a start URL, visit every page on the same subdomain and
print each page with the links found on it.

## Authoritative documents

Read these before changing anything; they are the source of truth, and this file only
restates the house rules.

- [docs/spec.md](docs/spec.md) — the original brief.
- [docs/requirements.md](docs/requirements.md) — what the program must do.
- [docs/architecture.md](docs/architecture.md) — how it is built and why.
- [docs/performance.md](docs/performance.md) — what was measured, changed and deliberately left.
- [docs/resilience.md](docs/resilience.md) — what the crawler does to survive a real site, and what it does not.
- [docs/tasks.md](docs/tasks.md) — the delivery breakdown.

A design change is written down in `architecture.md` **before** it is written in code.

## House rules

**Simplicity is the priority.** Prefer the obvious construction over the clever one. Do not
introduce an abstraction until there is a second caller for it. An interface exists here only
when it buys testability or a real seam — not on principle.

**Concurrency.** Reach for `sync` and `golang.org/x/sync/errgroup`. Avoid channels, `select`,
`sync.Cond` and raw `go` statements. The BFS wave design in
`architecture.md` §4 is what makes that achievable — understand it before altering the
engine, particularly why fan-out happens only on the main goroutine.

**Tests.** Full unit coverage. Every package ships its tests in the same commit as its
implementation. Table-driven where the shape fits. The engine is tested against a fake
`Fetcher` and a recording `Reporter` — no network in unit tests. One end-to-end smoke test
lands with the final task.

**Comments.** Minimum, ideally zero. Intent belongs in names and structure. A comment is
justified only for a non-obvious *why* that the code itself cannot express — never to restate
what the code does. Doc comments on exported identifiers are fine where they carry a rule
(for example the `Page.Err` invariant).

**Docs.** Keep edits to the files in `docs/` minimal, and additions especially so. They are
reference material, not a running log: record a decision once, in the one document that owns
it, and prefer editing an existing sentence over appending a new section. Do not restate in
one document what another already says — cross-reference instead. If a change does not alter
a requirement, the architecture or the task breakdown, it does not belong in `docs/` at all.

**Dependencies.** No crawling framework — the spec prohibits scrapy, go-colly and
equivalents; the traversal must be ours. Beyond that, reach for a library wherever it removes
code we would otherwise hand-roll: `github.com/PuerkitoBio/goquery` for HTML querying and
`golang.org/x/sync/errgroup` for concurrency are what we use today, not a closed list. A new
one needs to earn its place, not clear a bar.

## Before committing

```
make lint test
```

Both green, and `gofmt` clean.
