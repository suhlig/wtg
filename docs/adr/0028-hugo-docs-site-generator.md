# ADR 0028: Build the documentation site with Hugo, pinned as a Go tool in `go.mod`

- Status: Accepted
- Date: 2026-11-30
- Author: Steffen Uhlig

## Context

[ADR 0027](0027-scenario-docs-site.md) D13 chose Zola for the documentation site. Zola is a Rust program: building the site needs a binary that is not Go, that `go.mod` knows nothing about, and that therefore has to be fetched, pinned and checksummed by hand in CI (`ZOLA_VERSION` and `ZOLA_SHA256` in `pages.yml`) and installed by every contributor who wants to preview a page (`brew install zola`, or a download). Everything else the project builds, tests, lints and scans is a Go tool pinned in `go.mod` (`gotestsum`, `gosec`, `govulncheck`). ADR 0027 D13 already named Hugo as the fallback and gave two reasons against it: "many dependencies" and "heavier templating". The maintainer now wants the project to have no non-Go build dependency, so the fallback is taken up and both reasons are re-examined here.

### What was measured before writing this

Everything below was checked against the current tree, with Hugo v0.170.1 and a copy of `site/`. The first draft of this ADR kept Hugo in a nested module because of the cost in the root `go.mod`; the maintainer rejected that, and the table now records the measurement that settles it.

| Question | Result |
|---|---|
| Is Hugo maintained, and under which licence? | Latest release v0.170.1, published 2026-11-17 (v0.170.0 on 2026-11-13); the repository was pushed to on 2026-11-30. Apache-2.0 (`LICENSE` is the Apache text; the GitHub API reports `Apache-2.0`). This removes the EUPL-1.2 question that ADR 0027 D13 had to settle for Zola. |
| Can it run as a Go tool? | Yes. `go get -tool github.com/gohugoio/hugo@v0.170.1` and `go tool hugo` work. |
| What does it cost in the root `go.mod`? | About 150 new indirect modules (`go.mod` 168 → 241 lines, `go.sum` about 1000 lines), three direct dependencies moved (`golang.org/x/mod` v0.41.0 → v0.42.0, `golang.org/x/sync` v0.23.0 → v0.25.0, `golang.org/x/term` v0.46.0 → v0.47.0), and the `go` directive rises from 1.26.9 to 1.27.0 (Hugo's own requirement). The project moves to Go 1.27.4 as part of this change, so the raised directive is accepted. |
| Does it enlarge the `wtg` binary? | No. Go links only the packages that `main` imports, directly or through other packages; a `tool` directive adds modules to the module graph and `go.sum`, not code to the binary. Measured: `go build .` before and after the change gives 10,949,122 and 10,948,866 bytes, and `go version -m` lists the same 33 dependencies in both. The binaries differ only in the embedded build information. |
| Does Hugo build our content? | Yes. The existing 33 pages (29 content pages, 3 sections and the home page) build to 33 pages, and the text of every page is identical to Zola's once whitespace is ignored. Three settings were needed to get there: the typographer must be off (it turned `--help` into an en dash), the TOML front matter stays as it is, and `[extra]` becomes `[params]`. |
| Does the template language carry over? | Zola's `{% set %}{% include %}` transcript call becomes a shortcode. The base, section, page and home templates map one to one onto `baseof`, `list`, `single` and `index`. Navigation, sidebar and previous/next links are derived from section and page weights, which every page already has. 66 transcript calls and 6 internal links have to be rewritten. |
| Does it check internal links? | Not by itself. The embedded link render hook (`useEmbedded = "always"`) renders an unresolvable `.md` link without complaint, and `refLinksErrorLevel` only covers `ref` and `relref`. A 6-line render hook of our own that calls `errorf` on a page it cannot find does fail the build (tested with a deliberately misspelled link). |
| Does it check external links and anchors? | No. `zola check` does both. Only one page links to an anchor of its own (`#see-it-run`), and Hugo generates the same heading ids. |
| Raw HTML | Five pages contain a hand-written `<p class="note">`. With Hugo's default (`unsafe = false`) these are dropped with a warning. The generated `reference/cli.md` also contains `<cmd>`, `<workspace>`, `<repo>` placeholders outside code spans (18 places). **On the current Zola site the browser treats these as unknown tags and hides them**: the cell reads "see wtg" instead of "see wtg <cmd> --help". That is a defect of the existing site that the move made visible. |
| Is the Hugo binary free of known vulnerabilities? | No, as pinned by its own `go.mod`. `govulncheck -mode=binary` on a Hugo v0.170.1 build reports GO-2026-6278 (weak PRNG for the WebSocket mask key in `github.com/gorilla/websocket` v1.5.3) with 21 vulnerable symbols called from Hugo's code; which Hugo feature calls them was not traced. It is fixed in `v1.5.4-0.20240701034025-d67f41855da4`. With that module pinned, the scan finds no vulnerability that Hugo calls. One module-level finding remains (GO-2026-5932, `golang.org/x/crypto/openpgp`, in `x/crypto` v0.58.0): Hugo does not call it, and the scan of wtg itself reports one of the same kind, so the check of D3 passes on it. |
| Do the Zola extras matter? | Zola also wrote `search_index.en.js`, `elasticlunr.min.js`, `sitemap.xml`, `robots.txt` and `404.html`. No template loads the search index (`grep` finds no use), so it is dead weight. Output size drops from 748K to 384K. |
| What does a build cost? | The first `go tool hugo` compiles Hugo (about 8 s wall time on a laptop with a warm module cache; 38 s of CPU), later runs use the build cache. The site build itself takes about 30 ms. |

## Problem

Replace Zola by a build tool that is a Go dependency of the repository, without changing what the site says or where its pages live, and without losing the guarantees of ADR 0027 (D2, D5, D12).

## Decisions

### D1. Hugo replaces Zola as the site generator (decided)

[ADR 0027](0027-scenario-docs-site.md) D13 is amended: **the generator is Hugo, not Zola.** Everything else in D13 stands: publication on release tags and manual dispatch, GitHub Pages through `actions/deploy-pages`, per-job `permissions`, and a pull request that builds and checks without deploying. What changes is the supply chain: there is no separate download, checksum or version variable; the version is the one in `go.mod`, verified by `go.sum` and the Go checksum database.

Hugo is Apache-2.0 and is used only to build the site. It is not linked into wtg and not shipped in the published pages.

### D2. Pinned as a `tool` in the root `go.mod`, with Go 1.27.4 (decided)

`go get -tool github.com/gohugoio/hugo@v0.170.1` adds a `tool` directive next to `gosec`, `govulncheck` and `gotestsum`, and the site is built with `go tool hugo --source site`. The `go` directive of `go.mod` is raised to **1.27.4**, the version this change is made with, and CI and the Pages workflow take their Go version from it (`go-version-file: go.mod`).

- The binary does not grow (Context), so the dependency cost is limited to `go.mod`, `go.sum` and download time. Dependabot's existing `go-deps` group covers Hugo and its modules; no second entry is needed.
- The consequence is a minimum Go version: `go install github.com/suhlig/wtg@latest` now needs Go 1.27.4 or a toolchain that can fetch it. Go's own toolchain management does this by default.
- A nested module (`tools/hugo`) was designed and measured first. It kept `go 1.26.9` and the three direct dependencies in the root, at the price of a second module, a second Dependabot entry and `go -C` paths. It was rejected: the root cost is a version number and some lines of `go.sum`, and one module is simpler to maintain.

### D3. The pinned tool is scanned, and the one known vulnerability is pinned away (decided)

- `go.mod` requires `github.com/gorilla/websocket v1.5.4-0.20240701034025-d67f41855da4`, the fix for GO-2026-6278 (Context). The pin is a temporary override: once Hugo requires a fixed release itself, the line is dropped by `go mod tidy` or by hand.
- `make check-site-tool` builds Hugo and runs `go tool govulncheck -mode=binary` on it, and the Pages workflow runs it on every build. `govulncheck` exits non-zero only for a vulnerability that the code calls, so a Hugo bump that brings one fails there, not at the next audit; findings in modules that are required but not called are reported and do not fail the build, as in the root module. (`govulncheck ./...` only analyses what wtg imports, so a tool needs the binary scan.)

### D4. Zola constructs map to Hugo constructs as follows (decided)

| Zola | Hugo |
|---|---|
| `site/config.toml` (`base_url`, `[extra]`) | `site/hugo.toml` (`baseURL`, `[params]`) |
| `site/templates/{base,index,section,page}.html` | `site/layouts/{_default/baseof,index,_default/list,_default/single}.html` |
| `{% set id = "x" %}{% set step = N %}{% include "transcript.html" %}` (66 uses) | `{{< transcript id="x" step="N" >}}` (shortcode `site/layouts/shortcodes/transcript.html`) |
| `[link](@/guides/x.md)` | `[link](x.md)` / `[link](../guides/x.md)`, resolved by `site/layouts/_default/_markup/render-link.html` |
| `sort_by = "weight"`, `template = "section.html"` in `_index.md` | removed; layouts order by `.Pages.ByWeight`; the three `_index.md` files get a `weight` so that the navigation order stays Guides, Reference, FAQ |
| `[extra] nav_title` | `[params] nav_title` |
| hand-written `<p class="note">` | `{{< note >}}…{{< /note >}}` shortcode; raw HTML stays off (`unsafe = false`), which keeps the rule of [ADR 0027](0027-scenario-docs-site.md) D6 that no raw HTML reaches a page |
| Zola's smart punctuation: none | Hugo's typographer is **disabled**; the reference must show `--help`, not `–help` |
| `build_search_index = true` | dropped: nothing used it |
| `sitemap.xml`, `robots.txt`, `404.html` | `sitemap.xml` stays (Hugo default); `robots.txt` (an "allow everything" file) and a custom `404.html` are not generated: GitHub Pages serves its own 404 and no robots file means everything is allowed |
| syntect `monokai`, inline styles | Chroma `monokai`, `noClasses = true` (inline styles, as before) |

`site/static/style.css` and the page structure do not change, so the site looks the same. Page URLs do not change (`/guides/<name>/`, `/reference/<name>/`, `/faq/<name>/`), so nothing that links to the site breaks (README, skills, ADR text).

### D5. Missing transcripts and broken internal links fail the build (decided; amends ADR 0027 E9 and E10)

- The `transcript` shortcode calls `errorf` for an unknown id or step, with the page and line, and names `make transcripts`. This replaces the visible "Transcript not generated" box of ADR 0027 E9: a box can be published by accident, an error cannot. `tools/checkdocs` still reports the same problem earlier and with the list of all of them.
- The link render hook of D4 fails the build on an internal link that resolves to no page (E10). `make site` runs Hugo with `--panicOnWarning`, so an unresolvable link, a dropped raw HTML fragment or a deprecated setting also fails.
- **Leftover Zola syntax is silent in Hugo.** A `{% include %}` line or an `@/` link in a page is plain text to Hugo: no warning, no error, and the transcript simply does not appear. (The first negative test of this change missed exactly that, on the one page the conversion had skipped.) `tools/checkdocs` therefore fails on `{%` and `](@/` in any page, and on a `transcript` call that is not in the exact shortcode form, and its unit tests cover both.
- **What is lost.** `zola check` also followed external links and checked anchors. Hugo checks neither. External link rot becomes a [follow-up](#follow-ups); anchors are covered by hand for the one existing case.

### D6. Placeholders in generated reference text are escaped (decided)

`tools/gendocs` writes flag and command descriptions into Markdown tables. Text outside code spans such as `<cmd>` or `<workspace>` is raw HTML to a Markdown renderer. `gendocs` HTML-escapes `<` and `>` there. This repairs the hidden placeholders of the current site (Context) and keeps `unsafe = false` workable. Text that is already inside a code span or fence is not touched.

### D7. Commands and CI (decided)

- `make docs` keeps its meaning (transcripts, reference, content check). New: `make site` runs `docs` and then Hugo into `site/public`; `make serve` runs `docs` and then `hugo server --bind 127.0.0.1` (Hugo's default port is 1313). The `zola` calls are removed from the Makefile, the README and the workflow.
- `pages.yml` loses the Zola download and checksum step and the `ZOLA_*` variables. `actions/setup-go` takes its version from `go.mod`, which is now one that can compile Hugo.
- The rule of ADR 0027 D13 stands: only tags and manual dispatch deploy; every pull request builds, checks and uploads the artefact.
- `.gitignore`: `site/resources/` and `site/.hugo_build.lock` are added; `site/public/` stays.

## Edge cases

| # | Situation | Handling |
|---|-----------|----------|
| E1 | A contributor has a Go older than 1.27.4 | Go's toolchain management downloads the version named in `go.mod`, unless `GOTOOLCHAIN=local` is set, in which case Go says which version is required |
| E2 | Transcripts were not generated | The build fails and names `make transcripts` (D5) |
| E3 | A Hugo bump deprecates a setting or a template function | `--panicOnWarning` fails the Dependabot PR build; the fix is in `site/hugo.toml` or `site/layouts/`. The spike already showed one such warning (`languageCode`, replaced by `locale`) |
| E4 | A page needs raw HTML | It does not: add a shortcode (as for `note`) so that the page stays Markdown |
| E5 | A new vulnerability is found in a Hugo dependency | `make check-site-tool` fails on the next build (D3) |
| E6 | Hugo's output differs from Zola's in some detail the spike did not cover | The spike compared every page's text; the HTML structure of the layouts is ours. A visual check of the built site is part of the implementation |

## Implementation plan

All in one change, because a half-moved site does not build:

1. This ADR, the amendment notes in ADR 0027 (D2, D13, E9, E10, summary row), the index row and the follow-ups in `DESIGN.md`.
2. `go.mod` raised to Go 1.27.4 with the Hugo tool and the websocket pin; `site/hugo.toml`; layouts and shortcodes; `site/config.toml` and `site/templates/` removed.
3. Content: front matter, 66 transcript calls, 6 internal links, 5 notes, three section weights.
4. `tools/checkdocs` (shortcode syntax) with a test for the syntax; `tools/gendocs` (escaping) with a test.
5. `Makefile`, `pages.yml`, `.gitignore`, `README.md`.
6. Verification: `make docs`, a `--panicOnWarning` build, the vulnerability scan of D3, `make check-determinism`, unit tests, lint, and a look at the built site.

## Without wtg ([ADR 0022](0022-no-tool-dependency.md))

Build tooling and documentation only. No command, file format, git config key, remote ref or shared artefact of wtg changes, and a collaborator who does not use wtg sees only the same documentation site.

## Consequences

- Building the site needs Go and nothing else: no Rust binary, no download step, no checksum variable. The Hugo version is a dependency that Dependabot proposes and CI verifies.
- `go.sum` grows by about 800 lines that nobody reviews line by line, and `go.mod` by about 70, in exchange for no tool outside Go. The `wtg` binary is unaffected.
- wtg now requires Go 1.27.4 (D2), for everyone who builds or installs it.
- The first Hugo build on a fresh machine compiles Hugo, which takes longer than unpacking a binary; CI caches it.
- External links and anchors are no longer checked (D5).
- Hugo's templating (Go templates) replaces Zola's (Tera). The layouts are about 100 lines, so this is a small, one-time rewrite, and Go templates are the same language the project's own code and tools use.
- The README's one-page-per-concern setup is unchanged; the site is a little smaller (384K against 748K) because the unused search index is gone.

## Alternatives considered

- **Keep Zola.** Rejected by the maintainer's wish for no non-Go build dependency; the licence question of ADR 0027 D13 would stay open.
- **Hugo in a nested module `tools/hugo`, or behind a second `-modfile`.** Designed and measured, then rejected by the maintainer (D2): it avoided raising `go` and moving three direct dependencies, but the binary is unaffected either way, and a second module is more to maintain than the version bump it avoids.
- **Install Hugo as a downloaded binary, pinned and checksummed like Zola.** Rejected: that keeps the hand-maintained version and checksum this decision wants to get rid of.
- **A Go program of our own that renders the Markdown** (for example with goldmark). Rejected: it would be a static site generator to maintain, and Hugo already is one.
- **mdBook, Docusaurus, Starlight.** Same verdict as in ADR 0027 D13.

## Follow-ups

- Check external links in CI (Zola's `check` did this); for example with a link checker run from the Pages workflow. Needs a decision on which tool, since it must not add a non-Go dependency.
- Check internal anchors (`page.md#heading`) in the link render hook, if more pages start to link to anchors.
- Drop the `gorilla/websocket` pin in `go.mod` when Hugo requires a fixed version itself (D3).

## Decisions summary

| ID | Decision |
|----|----------|
| D1 | Hugo replaces Zola as the site generator; the rest of ADR 0027 D13 stands; the version is the one in `go.mod` |
| D2 | Hugo is a `tool` in the root `go.mod`, run as `go tool hugo`; `go` is raised to 1.27.4; the binary is unaffected; the nested-module variant was rejected |
| D3 | The pinned Hugo is scanned with `govulncheck -mode=binary`; `gorilla/websocket` is pinned past GO-2026-6278 |
| D4 | Zola constructs map to Hugo ones as tabled; `style.css`, page structure and URLs do not change; typographer off; `note` shortcode instead of raw HTML |
| D5 | Missing transcripts and broken internal links fail the build; `--panicOnWarning`; external links and anchors are no longer checked |
| D6 | `gendocs` escapes `<` and `>` outside code spans, which also repairs hidden placeholders on the current site |
| D7 | `make site` and `make serve` use Hugo; the workflow loses the Zola download; Go version and cache come from both modules |
