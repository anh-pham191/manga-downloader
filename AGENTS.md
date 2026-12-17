# AGENTS.md

Context for AI agents (Claude, Copilot, Cursor, etc.) and human
contributors picking up this project. Keep it short; surface only
what is non-obvious from reading the code.

## What this is

A single-binary Go CLI that mirrors a manga from a Cloudflare-
protected source site to local disk. See [`README.md`](./README.md)
for end-user docs and [`PLAN.md`](./PLAN.md) for the design +
acceptance criteria the v1 implementation was built against.

## Folder instructions

Read the folder's instructions file before editing there.

| Folder | Covers |
|---|---|
| [`internal/pageformat/`](./internal/pageformat/AGENTS.md) | Converting a chapter folder's pages to AVIF: format sniffing, encoder lookup and settings, notice fallback. |

## What's already settled (don't relitigate)

- **No headless browser.** We tried `chromedp` (both headless and
  visible). Cloudflare's Turnstile detects automation flags and
  loops the "verify you are human" checkbox forever. The project
  uses **manually pasted `cf_clearance` cookies + the matching
  User-Agent** instead. This is in `internal/fetcher/cookies.go`.
  Don't re-add chromedp; it doesn't work.
- **Cookie + UA must match.** Cloudflare binds `cf_clearance` to
  the exact User-Agent that solved the challenge. A mismatched UA
  causes a 403 immediately. The cookie file format requires both.
- **`.done` sentinel** is the single source of truth for "is this
  chapter complete?" — written only after every image in the
  chapter has been atomically renamed into place. `--resume` looks
  for this file, never at image counts.
- **One dead image does not fail a chapter.** `downloader.FetchChapterImages`
  writes a placeholder PNG (`comments.RenderNotice`) in the slot of any
  image whose fetch fails for a non-Cloudflare reason, reports it in the
  returned `[]MissingImage`, and the chapter still gets its `.ok`. Only a
  Cloudflare 403, a cancelled context, or *every* image failing is fatal.
  Missing images are not retried on later runs — the chapter is complete.
  A page whose bytes are not a readable image is handled the same way
  (`pageformat.ConvertDir` returns it as a `SkippedPage` and writes a
  notice), and counts towards "every image failing": a chapter whose
  image pages are all fetch misses or notices fails without `.ok`
  (`pipeline.executeTask`).
- **Every page is stored as AVIF.** `pipeline.executeTask` fetches the
  chapter, gives up its fetch slot, then runs `pageformat.ConvertDir`
  before writing `.ok`. `RunResult` checks for `avifenc` once before downloading
  any pages, and converts every other `.ok` scratch chapter before
  staging so a chapter left by an older binary cannot slip through.
- **403 = Cloudflare expiry.** The fetcher surfaces it as
  `fetcher.ErrCloudflareExpired`. Don't retry it; surface the
  refresh instructions.
- **Registry is the source of truth for manga URLs.** `<root>/.registry.json`
  (`internal/registry`). `update-all` never scans archives for URLs;
  an archive without an entry is invisible to it until `register`ed.
- **Domain-moved vs token-expired is decided by `fetcher.Classify`.**
  403 → Cloudflare, always. DNS/connect/TLS → host unreachable. Only the
  latter may prompt for a new domain. Don't merge these paths.

## Architecture seams

- **`site.Site`** (`internal/site/site.go`) — one method per page
  type (`ListChapters`, `ChapterImages`). Selectors live behind it
  so a DOM change is isolated to one package.
- **`fetcher.Fetcher`** — `Get` and `Post` (the latter drives comment
  pagination, see below). Real impl uses `net/http` with a cookie jar;
  tests inject a fake. Retries, jitter, and the cf-expiry detection
  live in the real impl, not in callers.
- **`downloader.Downloader`** — pure orchestration. Knows nothing
  about HTTP or selectors. Tested with `fakeSite` + `fakeFetcher`
  in `downloader_test.go`.
- **`site.Site.Search`** — title search via `POST /frontend/search/search`
  (form `search`, `type=0`). Used only by `discover`.
- **`pipeline.UpdateAll`** — iterates the registry running `Resume`;
  injectable `Runner`/`AskDomain` for tests.

If you're adding a new source site, your work is almost entirely
inside `internal/site/<sitename>/`. Don't reach into `downloader`
or `fetcher`.

## Comments

Each chapter's reader comments are scraped and rendered into a single
comments page inside the chapter folder (the `zzz-` prefix sorts it
last in the `.cbz`). Logic lives in `internal/comments/`. It is
rendered as `zzz-comments.png` (`layout.LegacyCommentsFilename`) and
converted with the pages to `zzz-comments.avif`
(`layout.CommentsFilename`). `layout.IsCommentsEntry` accepts both
names, because an archive restored from before AVIF still holds the PNG.

- **Replies are scraped one level deep.** A top-level comment with a
  "N phản hồi" expander gets `Comment.Replies` from the same endpoint
  with `parent_id=<id>` (what the browser's `loadReply(<id>)` does).
  The site threads a reply-to-a-reply under the same top-level comment,
  so there is no deeper nesting. The replied-to name (the `<strong>` that
  opens the body) goes into `ReplyTo` and renders as `@name`. Reply
  paging is unverified: `scrapeReplies` asks for `page=2..` only while
  short of the expander count and the last page brought new IDs. Reply
  failures are swallowed and never fail the chapter. Replies render
  indented under their comment with a thread bar.
- **Site emotes render as still images.** Emote `<img>` tags in a
  comment body become a private-use placeholder rune in `Comment.Body`
  that indexes `Comment.Emotes` (first GIF frame, drawn 40px tall).
  Emote URLs are fetched once per process (`internal/comments/emote.go`
  cache, failures included); a dead emote leaves an empty slot and never
  fails the comments page.
- **Up to 5 pages per chapter.** Page 1 is server-rendered in the
  chapter HTML; pages 2..`maxCommentPages` (=5) are POSTed to
  `/frontend/comment/list`. The loop stops early at the first page
  that yields zero comments (`internal/comments/scraper.go`). There is
  no cross-page dedup — correctness past the last real page relies on
  the server returning an empty page.
- **`--refresh-comments`** (CLI flag, `sync-comments` mode only)
  re-scrapes and **replaces** comments on chapters that *already* have
  a comments page. Without it, `sync-comments` only backfills chapters
  that are *missing* comments. The flag is warned-and-ignored in
  `resume`/`sync-manga`, and is intentionally not exposed over MCP.
  New chapters pulled by `sync-manga`/`resume` already get 5 pages with
  no flag, because `executeTask` calls `comments.Scrape` for every
  task regardless of kind.
- **Staging replaces, never duplicates.** Replacement is keyed by
  page stem (`chap-XXXX/<name-without-extension>`), so a new
  `zzz-comments.avif` replaces an old `zzz-comments.png`, and `001.avif`
  replaces `001.jpg`. `archive.stageViaGoZip` skips copying any
  existing entry with a scratch page's stem. The large-archive
  `stageViaOSZip` path copies the archive to its temp file, runs
  `zip -nw -d` there for same-stem entries with a different name (only
  when there are any), then lets `zip` freshen same-named entries; the
  live archive is untouched until the verified rename. A refresh
  that scrapes zero comments writes no file and leaves the old comments
  intact — it never deletes.

## Testing conventions

- **TDD**: parser tests are written first against checked-in HTML
  fixtures, then the parser is implemented until green.
- **Fixtures are synthetic.** They mirror the DOM contract of the
  real site (`.works-chapter-list`, `.page-chapter > img`,
  lazy-load via `data-original`). If you change selectors, update
  the fixture in the same commit.
- **Never modify a test to match a regression.** Tests are the
  spec. If a test fails, fix the implementation or update the test
  *and* the fixture *and* explain why.
- `go test ./... && go vet ./... && gofmt -l .` must be clean
  before any commit.

## Code style

- **Idiomatic Go.** Small interfaces, `errors.Is/As`, `%w`-wrapped
  errors, table-driven tests. No factories, no DI containers.
- **Comments explain *why*, not *what*.** The "why" tends to be a
  Cloudflare or filesystem hazard — see the comments in
  `internal/fetcher/http.go` and `internal/downloader/downloader.go`
  for the pattern.
- **Hazards are documented inline.** When you mitigate a real-world
  failure mode (hot-link `Referer`, partial download corruption,
  zero-image silent success), reference the hazard ID from
  [`PLAN.md`](./PLAN.md) §4 in the comment.

## Operating rules for agents

- **No git commits without explicit human approval.** Even if all
  tests pass.
- **No destructive ops without explicit approval.** Wiping
  `downloads/` or `~/Documents/Manga/<title>/` requires a "yes,
  delete" from the user.
- **Don't run the full download against a real site as a test.**
  Use `--to 3` or smaller for smoke tests.
- **Don't paste secrets into the repo.** The cookie file lives at
  `~/Library/Application Support/downloader/cookies.json`. It must
  never be committed. `.gitignore` is configured but check before
  staging.
- **Public-facing materials must avoid naming the specific source
  site or specific manga titles.** The repo is public. Use generic
  placeholders ("the source site", "<manga-url>", etc.) in README,
  AGENTS, PLAN, code comments, and commit messages. If you need to
  test, use `example.com` and "Sample Manga" in fixtures.

## Post-download packaging

After every download (including resumes that pick up new chapters),
the standard step is `./package-cbz.sh` to bundle each manga folder
into a `.cbz` next to it. **Do this automatically when the user
finishes adding a manga unless they say otherwise.**

For ongoing mangas that get new chapters later, the same
`package-cbz.sh` run handles the append: `zip -u` adds only the new
chapter folders to the existing `.cbz` without rebuilding the
archive. Do **not** unzip + rezip — it's wasteful and the user
already considered it.

The script lives in this repo at `package-cbz.sh`.

## Domain rebrands

The source site has been observed to rebrand (changing TLD or full
domain) periodically. Symptoms look identical to a Cloudflare
expiry — every request 403s — but cookie refreshes don't help. To
diagnose: `curl -sIL https://<old-domain>/` and watch for a
redirect to a new host. Fix: update the URL passed to the binary,
change `domain` in `cookies.json`, and `sed`-rewrite the URLs in
every `<manga-root>/.chapters.json` to the new host.

## Known limitations

- One source site (the one whose selectors live in
  `internal/site/source/`).
- Comments are capped at 5 top-level pages per chapter (replies to
  those comments are included; see [Comments](#comments)).
- Cookie expires mid-run on very long mangas; the user has to
  refresh and re-invoke with `--resume`. There is no automated
  refresh path because re-solving Turnstile requires a human.
- No CBZ packaging *during* download (use `package-cbz.sh`
  afterwards). No `ComicInfo.xml`. No watch mode.
