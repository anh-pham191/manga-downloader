# AGENTS.md

Context for AI agents (Claude, Copilot, Cursor, etc.) and human
contributors picking up this project. Keep it short; surface only
what is non-obvious from reading the code.

## What this is

A single-binary Go CLI that mirrors a manga from a manga site to local
disk. Three kinds of site: the original source (`internal/site/source/`,
empty kind), Madara theme sites (`madara`) and "ComicService.asmx"
platform sites (`comicservice`); the source and comicservice sites are
behind Cloudflare. See [`README.md`](./README.md)
for end-user docs and [`PLAN.md`](./PLAN.md) for the design +
acceptance criteria the v1 implementation was built against.

## Folder instructions

Read the folder's instructions file before editing there.

| Folder | Covers |
|---|---|
| [`internal/pageformat/`](./internal/pageformat/AGENTS.md) | Converting a chapter folder's pages to AVIF: format sniffing, encoder lookup and settings, notice fallback. |
| [`internal/siteresolve/`](./internal/siteresolve/AGENTS.md) | Mapping a site kind to its adapter and capabilities (comments, extra tool checks); detecting the kind of a new URL. |
| [`internal/site/madara/`](./internal/site/madara/AGENTS.md) | Adapter for WordPress "Madara" theme sites: AJAX chapter list, chapter numbers from slugs, image or Drive PDF chapter pages. |
| [`internal/site/comicservice/`](./internal/site/comicservice/AGENTS.md) | Adapter for "ComicService.asmx" platform sites: JSON chapter list, chapter numbers from `chapter_num`, page images and their CDN Referer. |
| [`internal/gdrive/`](./internal/gdrive/AGENTS.md) | Downloading a shared Google Drive file; a Drive 403 is a refusal, not Cloudflare expiry. |
| [`internal/pdfpages/`](./internal/pdfpages/AGENTS.md) | Turning a PDF into numbered page images with poppler: which pages keep their original bytes and which are rendered. |
| [`internal/packpages/`](./internal/packpages/AGENTS.md) | `pack-pages`: hand-collected chapter folders and their `comments.json` packed into the archive; never replaces a chapter. |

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
  source-site 403 (Cloudflare expiry), a cancelled context, or *every*
  image failing is fatal; a 403 on any other kind of site is an ordinary
  miss (see "403 = Cloudflare expiry").
  Missing images are not retried on later runs — the chapter is complete.
  A page whose bytes are not a readable image is handled the same way
  (`pageformat.ConvertDir` returns it as a `SkippedPage` and writes a
  notice), and counts towards "every image failing": a chapter whose
  image pages are all fetch misses or notices fails without `.ok`
  (`pipeline.executeTask`).
- **An empty chapter is skipped, not failed.** An adapter returns
  `site.ErrEmptyChapter` when a chapter page is there but holds no
  pages yet. `pipeline.runTasks` logs it, writes no `.ok`, stages
  nothing and counts it in `Result.Empty`; it does not count towards
  `Failed`, so the run (and `update-all`) still
  succeed, and the next run retries it.
- **Every page is stored as AVIF.** `pipeline.executeTask` fetches the
  chapter, gives up its fetch slot, then runs `pageformat.ConvertDir`
  before writing `.ok`. `RunResult` checks for `avifenc` once before downloading
  any pages, and converts every other `.ok` scratch chapter before
  staging so a chapter left by an older binary cannot slip through. A
  leftover is converted before any download; one whose pages clash
  (`pageformat.ErrStemClash`) is logged and its scratch folder removed,
  so it is downloaded again (this run, if planned) and never blocks
  staging. Any other conversion error fails the run and deletes nothing.
- **What a 403 means is the kind's `siteresolve.ForbiddenPolicy`.**
  The fetcher surfaces every 403 as `fetcher.ErrCloudflareExpired`;
  don't retry it. `siteresolve.Adapter.Forbidden` (carried as
  `pipeline.Opts.Forbidden`) decides which 403s `RunResult` turns into
  `fetcher.ErrSiteRefused` (never wraps the Cloudflare error; a refused
  image is a placeholder, and the CLI prints "site refused"):
  `ForbiddenExpiry` (zero value, the source) none, so a 403 from its
  separate image host still aborts the chapter; `ForbiddenPageHost`
  (comicservice) those whose request's registrable domain differs from
  the title page's (`fetcher.ForbiddenOffHost`, its image CDN);
  `ForbiddenRefusal` (Madara) all. Only the run's own reads are wrapped:
  the preflight and the User-Agent heal read through the raw fetcher.
  Each Cloudflare site has its own `cf_clearance`, set per registrable
  domain with `downloader set-token`; token expiry prints
  `forbiddenHint`'s `<host>: token expired or missing — run "downloader
  set-token <host> <value>"`. The cookie file keeps one `user_agent`:
  every token is pasted from the owner's one browser. Writers
  (`SetClearance`, `SaveUserAgent`) lock `cookies.json.lock`, re-read,
  and replace the file by rename.
  `gdrive` replaces a Drive 403 with `gdrive.ErrDriveRefused`.
  A 403 before the kind is known (the User-Agent heal or
  `siteresolve.Resolve` on a URL the registry does not hold) goes
  through `siteresolve.ForbiddenBeforeKind`: it names the host and says
  to set that host's token or register with `--kind`, and still wraps
  `ErrCloudflareExpired`. The heal stays before `Resolve`, so a Chrome
  update is still repaired silently; `register` has no heal.
- **Registry is the source of truth for manga URLs.** `<root>/.registry.json`
  (`internal/registry`). `update-all` never scans archives for URLs;
  an archive without an entry is invisible to it until `register`ed.
  `Registry.Save` re-reads the file under its lock and replays only this
  process's own changes, so a long `update-all` cannot drop an entry or
  kind another process wrote meanwhile.
- **`update-all` works per (kind, host) group.** `--kind a[,b]` limits
  a run to those kinds (empty kind = source); runs of different kinds
  may run at once. Before any entry runs, each group whose kind uses the
  cookie (`Forbidden != ForbiddenRefusal`; Madara never) gets one
  User-Agent heal and one probe of its first active entry
  (`FirstEntryOfGroup`). A group's host drops a leading "www." (one
  token covers both spellings). A 403, a heal error, or an unanswered
  domain move stops only that group (`StoppedGroup`), as do a 403
  mid-run on a cookie kind (`stopsGroup`) and missing tools (every host
  of the kind); the CLI prints a hint per stopped group, token stops
  last (`status.sh` reads the last 3 lines for "site returned 403"),
  and exits 1. Only a missing encoder or a failed registry save ends
  the whole run with an error. The first group to verify a
  User-Agent settles it for the run: a later group whose token needs
  another stops with "tokens from different Chrome versions — run with
  --kind", and the settled one is put back.
- **Domain-moved vs token-expired is decided by `fetcher.Classify`**
  on raw-fetcher reads (the preflight). There a 403 → Cloudflare
  (that host's token), always, whatever the kind's policy; DNS/connect/
  TLS → host unreachable. Only the latter may prompt for a new domain.
  Don't merge these paths.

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
- **`siteresolve.For`** — the one place a site adapter is built. The
  registry entry's optional `kind` picks it (empty = the original
  source). `siteresolve.Resolve` is what the CLI sync paths
  call: a registry entry with the same name and URL settles the kind,
  otherwise one GET of the manga page and `Detect`. The resolved kind
  is written back to the registry after the run.
  `pipeline.Opts.NoComments` and `Opts.Preflight` carry the adapter's
  capabilities; the pipeline never switches on the kind.
- **`site.ImageRef.Kind`** — `KindImage` (zero value) or `KindPDF`.
  `downloader.FetchChapterImages` hands a chapter of `KindPDF` refs to
  `gdrive.Download` and `pdfpages.Extract` (the PDF goes to the system
  temp dir, each part numbered on from the last); a refused or
  unreadable PDF fails the chapter, never a single-page placeholder.
  The pages then go through `pageformat.ConvertDir` like any other.
- **`pipeline.UpdateAll`** — iterates the registry running `Resume`;
  injectable `Runner`/`AskDomain`/`Healer` for tests. `Resolve` gives
  every entry its adapter once per run (default: `siteresolve.For` with
  the run's fetcher and logger). A domain move rewrites only the entries
  of that group's kind on that group's old host.

If you're adding a new kind of site, your work is almost entirely
inside `internal/site/<platform>/`, plus its case in
`siteresolve.For` and `Detect`. Don't reach into `downloader` or
`fetcher`.

## Comments

Only the original source has comments this tool reads; Madara and
comicservice adapters set `NoComments`, so their chapters get no
comments page and `sync-comments` does nothing for them.

Each chapter's reader comments are scraped and rendered into a single
comments page inside the chapter folder (the `zzz-` prefix sorts it
last in the `.cbz`). Logic lives in `internal/comments/`. It is
rendered as `zzz-comments.png` (`layout.LegacyCommentsFilename`) and
converted with the pages to `zzz-comments.avif`
(`layout.CommentsFilename`). `layout.IsCommentsEntry` accepts both
names, because an archive restored from before AVIF still holds the PNG.
`pack-pages` also writes per-page comments pages (`003_comments.avif`);
those are neither pages nor the chapter's comments (see
[`internal/packpages/AGENTS.md`](./internal/packpages/AGENTS.md)).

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
  `resume`/`sync-manga`.
  New chapters pulled by `sync-manga`/`resume` already get 5 pages with
  no flag, because `executeTask` scrapes comments for every task
  regardless of task kind, unless the site has none (`Opts.NoComments`).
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
- **Finding a title the registry doesn't have:** read
  `SOURCES.local.md` in the repo root if it exists. It is gitignored
  because it names real sites; keep those names out of tracked files.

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

Sites rebrand (a new TLD or a new domain) now and then. An unreachable
host (DNS, connect, TLS) makes `update-all` ask for that group's new
host, or take it from `--domain` (which needs exactly one `--kind`, and
answers only the first unreachable group of it; any later one stops
with the domain-move hint).
The candidate is probed first: if it answers, the entries of that kind
on the old host are rewritten; if it answers 403, nothing is rewritten
and the run says to `downloader set-token <newhost> <value>` and re-run
with `--kind <kind> --domain <newhost>`. A move that still 403s with a
fresh token looks like expiry: `curl -sIL https://<old-domain>/` shows
the redirect. Cached chapter URLs in `<manga-root>/.chapters.json` keep
the old host until rewritten with `sed`.

## Known limitations

- `discover` searches only the original source. `register` detects
  the kind with one GET of a new or changed URL (which needs the cookie
  file); `--kind` skips the request.
- The cookie file is required even when only Madara sites are
  registered.
- Drive PDFs are held in memory and share the fetcher's 90 s
  per-attempt timeout; a very large volume on a slow link fails every
  attempt (follow-up: stream to disk with a longer timeout).
- Comments are capped at 5 top-level pages per chapter (replies to
  those comments are included; see [Comments](#comments)).
- Cookie expires mid-run on very long mangas; the user has to run
  `set-token` with a fresh value and re-invoke with `--resume`. There is no automated
  refresh path because re-solving Turnstile requires a human.
- No CBZ packaging *during* download (use `package-cbz.sh`
  afterwards). No `ComicInfo.xml`. No watch mode.
