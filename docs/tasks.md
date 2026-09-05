# Tasks

Five units of work: one initialisation pre-task and four delivery tasks. Each is sized for a
single focused session and ends green — `make lint test` passes and the package ships with
its tests in the same commit.

Requirement IDs refer to [requirements.md](requirements.md).

---

## Task 0 — Project initialisation

No product code. Establishes the toolchain so later tasks only write crawler logic.

**Deliverables**

- `go mod init github.com/razvanmuscalu/simple-web-crawler` (Go 1.27).
- Dependencies: `github.com/PuerkitoBio/goquery` (HTML parsing), `golang.org/x/sync` (errgroup).
- `.gitignore` — built binary, coverage output.
- `.golangci.yml` — `govet`, `errcheck`, `staticcheck`, `revive`, `ineffassign`, `misspell`.
- `Makefile` — `build`, `test`, `lint`, `cover`, `e2e`.
- Empty package directories per [architecture.md](architecture.md) §2.

**Covers** N6 (dependency policy).

**Done when** `make lint test` passes on the empty tree and `make build` produces a binary.

---

## Task 1 — `internal/link`

Pure URL and HTML handling. No I/O, no concurrency. Everything fiddly about this project
lives here, which is why it is isolated and goes first.

**Deliverables**

- `Normalise(base *url.URL, href string) (string, bool)` — resolves, drops fragment,
  lowercases scheme and host, empty path to `/`, strips default ports, keeps query. Reports
  `false` for non-HTTP schemes and unparseable input.
- `SameHost(a, b *url.URL) bool` — case-insensitive host match, port included.
- `Extract(base *url.URL, body io.Reader) ([]string, error)` — `<a href>` only, honouring
  `<base href>`, via `github.com/PuerkitoBio/goquery`.

**Covers** R-2.1, R-2.2, R-2.3, F3.

**Tests** — table-driven: relative paths (`../x`, `./x`, `/x`, `x`), protocol-relative
(`//host/x`), fragments, query strings, `mailto:`/`tel:`/`javascript:`/`data:`, malformed
hrefs, missing `href`, `<base href>` present and absent, uppercase hosts, explicit `:443` vs
implicit, `crawlme.monzo.com` vs `monzo.com` vs `www.monzo.com`, malformed HTML.

---

## Task 2 — `internal/fetch`

**Deliverables**

- `Fetcher` interface as specified in [architecture.md](architecture.md) §3.
- HTTP implementation: per-request timeout via `context`, `2xx` gate, `text/html`
  content-type gate, final URL after redirects, body close discipline.
- Sentinel errors `ErrBadStatus` and `ErrNotHTML`, wrapped with `%w`.

**Covers** R-2.4, N2, F6 (error surface).

**Tests** — against `httptest`: `200` HTML, `404`, `500`, `200` with
`Content-Type: application/json`, a redirect chain asserting `finalURL`, a handler that
hangs asserting the timeout fires, and that the body is closed on every path.

---

## Task 3 — `internal/crawl`

The engine. The centrepiece of the exercise.

**Deliverables**

- `Page` and `Reporter` types.
- The BFS wave loop from [architecture.md](architecture.md) §4.
- `claimUnseen`: host-filter, test-and-set, `--max-pages` truncation.
- `--max-depth` as the loop bound.
- Redirect handling: `Page.RedirectURL`, the final URL marked visited, and no links from a
  redirect that left the subdomain.

**Covers** F1, F2, F4, F5, F6, F7, N1, N3, N5, and the `--max-depth` / `--max-pages` rows of
R-4.

**Tests** — fake `Fetcher`, recording `Reporter`, no network:

- a simple two-level site produces the expected waves in the expected order;
- a cycle (`A→B→A`) terminates, each page fetched once;
- a self-link terminates;
- the same URL linked from several pages in one wave is fetched once;
- external links appear in `Page.Links` but are never fetched;
- `--max-depth` stops at the right level;
- `--max-pages` is never exceeded, including when a single wave would overshoot it;
- a page whose fetch fails is reported with `Err` set and empty `Links`, and the crawl
  continues;
- concurrency never exceeds the limit (fake `Fetcher` tracks peak in-flight);
- pages within a wave are sorted by URL regardless of completion order;
- a redirect sets `RedirectURL`, resolves links against the final URL, and leaves the target
  neither fetched nor reported when a later page links to it;
- a redirect off the subdomain yields no links.

---

## Task 4 — `internal/app`, CLI, reporter, and end-to-end

**Deliverables**

- `internal/report` — text `Reporter` matching the format in [requirements.md](requirements.md) §5.
- `internal/app` — `Run(ctx context.Context, args []string, out io.Writer) error`: flag
  parsing via a `flag.NewFlagSet`, validation, construction of the fetcher, reporter and
  crawler, and the crawl call.
- `cmd/crawler/main.go` — the whole file, holding no decisions:
  ```go
  func main() {
      err := app.Run(context.Background(), os.Args[1:], os.Stdout)
      if err != nil {
          fmt.Fprintln(os.Stderr, err)
          os.Exit(1)
      }
  }
  ```
- `README.md` — usage, worked example, and a short design summary pointing at these docs.
- The end-to-end smoke test.

**Covers** R-4 (all flags and exit codes), R-5, N4, N7.

**Tests**

- `report`: fixed `[]Page` in, exact string out, including a page with `Err` set.
- `app`: missing start URL, unparseable start URL and invalid flag values each return an
  error; valid arguments return nil and write to the supplied writer, as does an unreachable
  start page. Plain unit tests — no process spawned.
- **End-to-end**: an `httptest` site with several pages, a cycle, external links, a page that
  404s and a non-HTML page; call `app.Run` with a `bytes.Buffer` and assert the exact output.
  This is the one test that proves the pieces fit together.

---

## Follow-ups (not scheduled)

Deliberate scope cuts from [requirements.md](requirements.md) §6, recorded with their
attachment points so the cost of adding them is visible.

- **`robots.txt` compliance** — fetch and parse once at startup; the resulting predicate
  joins the host check inside `claimUnseen`. Needs a rule parser and its own tests.
- **Politeness delay / rate limiting** — a limiter consulted inside `fetchPage`, before the
  `Fetcher` call. Interacts with `--concurrency`; both would need documenting together.
- **Retries with backoff** — a decorator implementing `Fetcher` and wrapping the real one.
  This is the first caller that would branch on `fetch`'s sentinel errors, and the point at
  which a concrete error type may start to earn its place.
