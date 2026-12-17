# Third Site Kind ("comicservice") Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Download and update titles from sites built on the "ComicService.asmx" comic platform, with comments. Each Cloudflare-protected site has its own token, and update runs can be limited to one site kind and run side by side.

**Architecture:** Two PRs. PR A deletes the MCP server. It is running separately on `chore/remove-mcp`, and PR B branches from `main` after PR A merges. PR B adds `KindComicService` beside `source` and `madara`. It adds:
- an adapter in `internal/site/comicservice`;
- a comment reader in `internal/comments`;
- per-kind comment readers on `siteresolve.Adapter`;
- per-host tokens through a new `set-token` command, with the cookie file locked;
- `update-all --kind`;
- token expiry, User-Agent healing and domain moves handled per kind and host.

**Tech Stack:** Go: `internal/fetcher` over `net/http`, `goquery`, `encoding/json`, `golang.org/x/net/publicsuffix` (already a dependency), the existing `pageformat` AVIF step, and `comments.Render`.

**Spec:** this file. Decisions agreed with the owner:
1. Comments are included for this kind.
2. Each Cloudflare site has its own `cf_clearance`. Runs for different kinds may run at the same time; one run stays sequential.
3. When a kind's host is unreachable, the run asks for that kind's new domain and rewrites only that kind's entries on the old host.
4. The MCP server is removed entirely, as PR A.

Two of the owner's requests are already done:
- The leftover-chapter fix is on `main`: `convertMarked` runs before `runTasks` (`pipeline.go:174-179`), and `TestRunResult_UnconvertibleLeftoverIsDownloadedAgain` covers it.
- Every Madara-kind title is registered and marked finished.

**Order:** PR B's adapter and comment tasks (B1, B2a, B2b, B3) can start on `main` now. B4a onwards touch code that PR A deletes, so they start once PR A has merged, or rebase onto it.

## Global Constraints

- **Public repo:** no real hostnames or manga titles in code, tests, fixtures, docs, this plan or commit messages. Use `example.com`, `img.example.net` and "Sample Manga". Captured fixtures are rewritten before they are committed.
  - B5 also replaces the real hosts already in the code it edits: the `discover --site` default and usage text, and the `promptDomain` example.
- **Kind:** `comicservice`, stored as `"kind": "comicservice"`. An empty kind is the original source, everywhere, including filters.
- **One User-Agent:** `cookies.json` keeps a single `user_agent`. Every token is pasted from the owner's one browser, so all tokens share it. This is recorded in the root `AGENTS.md`.
- **Gates**, once per change, after each task's last edit: `go build ./... && go test -count=1 ./... && go vet ./... && gofmt -l .`. All must be clean, with `avifenc` and poppler installed. A gate that is already fresh is not re-run.
- **Budgets:** source files ~800 lines; folder `AGENTS.md` files ~20–40 lines; one home per rule.
- **No network in tests.** Live checks are done only by the orchestrator, on a throwaway root, with `--to 2`.
- **Never** overwrite `bin/downloader` in place while it may be running. Build beside it and `mv`.
- **Commits** follow the owner's approval of this plan. Commit messages are in NZ English; comments describe the present.

## Review Focus

1. **A 403 from a comicservice page host** is that site's token expiring or missing.
   - It stops only that site and names the host plus the `set-token` command.
   - A 403 from its image CDN (a different registrable domain) is a per-image refusal, written as a placeholder.
   - The source keeps treating every 403 as expiry, including on its separate image host.
   - *Tests:* B4c `TestForbidden_PageHostPolicy` and `TestForbidden_SourceImageHostStillExpiry`.
2. **`update-all --kind comicservice`** must not depend on the source token, or on the source host being reachable. *Test:* B5 `TestUpdateAll_KindRunIgnoresOtherKinds`.
3. **Two runs at once** must not lose each other's registry or cookie-file writes. *Tests:* B4c `TestCookieFile_ConcurrentWriters`, and B5 `TestUpdateAll_ConcurrentKindsKeepBothTouches` (a pin: it passes today because `Registry.Save` merges).
4. **Chapter numbers** that are JSON numbers, strings, decimals, text or duplicates never drop or overwrite a chapter silently. *Test:* B2 `TestListChapters_Numbers`.
5. **A domain move on a comicservice kind** must not rewrite another comicservice site's entries. If the new host has no token yet, the run says to set one. *Tests:* B5 `TestUpdateAll_DomainMoveOnlyOldHost`, `TestUpdateAll_DomainMoveNeedsToken`.

---

## PR A — remove the MCP server (in progress on `chore/remove-mcp`)

### Task A1: Delete MCP and everything only it uses

- **`discover` helper:** `discover` uses `mcp.ListManga` only for the names of the archives. Replace that with `archiveNames(root string) ([]string, error)` beside `runDiscover`, with a new test. Delete `ListManga`, `MangaEntry`, `buildEntry` and `fillRegistryFields` together with `internal/mcp`.
- **Commands and dependencies:** remove the MCP command and its usage text from `main.go`, then run `go mod tidy`.
- **Docs:** remove MCP from `README.md` and `AGENTS.md`. Rules that only MCP had are deleted; rules shared with the CLI are reworded to name the CLI.
- **Acceptance:**
  - the gates are clean;
  - `grep -rni mcp --include='*.go' --include='*.md' . | grep -v -e docs/superpowers/plans -e docs/superpowers/specs` returns nothing.

---

## PR B — the comicservice kind

### Task B1: Capture and sanitise fixtures (orchestrator, needs the owner's live token)

**Files:** Create `internal/site/comicservice/testdata/` and `internal/comments/testdata/comicservice/`.

- [ ] **Step 1:** Use `curl` with the owner's `cf_clearance`, the cookie file's `user_agent`, and **the same header set `HTTPFetcher` sends** (`internal/fetcher/http.go`, including its image `Accept` header on every GET). Requests go to the page host; image requests set Referer to `https://<host>/`.
  - Then vary one header at a time, and record which headers each endpoint actually needs and what content type it returns.
  - Also record:
    - the chapter list's order (newest first or oldest first);
    - whether the title page itself returns 403 without a token, which the User-Agent heal probe depends on;
    - whether the comment endpoint is a GET, a form POST or a JSON POST.

  Save:
  - `title.html`, the title page;
  - `chapters.json`, from `/Comic/Services/ComicService.asmx/ChapterList?slug=<slug>`. Fetch it twice, once with and once without `X-Requested-With`, and record whether the header is needed;
  - `chapter.html`, one chapter page;
  - the comment list for a chapter with at least 2 pages of comments, `comments-1` and `comments-2`, in whatever format the site returns. Find the endpoint, method and parameters in the site's `main.js` and `comment.js`;
  - one reply-thread response, if replies are fetched separately;
  - `challenge.html`, a 403 challenge page;
  - one image response from the image CDN without a Referer, to record its status code.
- [ ] **Step 2:** Rewrite every real host to `example.com` or `img.example.net`, slugs and titles to `sample-manga` and "Sample Manga", and user names to `reader1`, `reader2` and so on. Otherwise keep the structure.
- [ ] **Step 3:** Grep **the files PR B adds or changes** (`git diff --name-only main`) for every registered host and library title, and confirm there are no hits.
  - Older leaks already on `main` are not part of this check: `internal/comments/testdata/chapter-with-comments.html`, `scraper_test.go`, `classify_test.go`, `search_test.go` and `cmd_registry_test.go`.
  - Record those as a follow-up clean-up PR. B5 replaces the ones in code it edits.
- [ ] **Step 4:** Record the results:
  - the chapter-list contract (field types, whether the header is needed) goes in `internal/site/comicservice/AGENTS.md`;
  - the comment and reply contract goes in a new `internal/comments/AGENTS.md`, listed in the root index.

### Task B2a: Pure refactor — share position numbering (own commit)

- Move madara's `numberByPosition` to `internal/site/position.go` as `site.NumberByPosition(items []site.Numbered) (notes []string)`, with `type Numbered struct{ URL, Number string; HasNumber bool }`.
  - It fills `Number` in place for items without a number.
  - It returns the notes in madara's exact form, `numbered by position: <url> -> N`, which madara logs as before.
- madara's `parse.go` adapts to the new type. That is a real edit, but behaviour stays unchanged.
- **Acceptance:** madara's test bodies are unchanged; the gates are clean.

### Task B2b: `internal/site/comicservice` adapter

**Files:** Create `internal/site/comicservice/comicservice.go`, `parse.go`, `comicservice_test.go` and `AGENTS.md`, and add the index line to the root `AGENTS.md`.

Modify `internal/fetcher` only if B1 found that a header must differ from the fetcher's defaults:
- add `Request.Headers map[string]string`, which overrides any default header, including `Accept`;
- update the fakes to match;
- add a test proving an override replaces the default.

**Interfaces:**
- **Site type:** `type Site struct { Fetcher fetcher.Fetcher; Logger *log.Logger; mu sync.Mutex; pages map[string]int }` implements `site.Site`. `pages` maps each chapter URL to its listed `image_num`, filled by `ListChapters` and read by `ChapterImages` under `mu`. A nil `Logger` is allowed.
- **Parsing functions:**
  - `func ParseChapterList(body []byte, mangaURL string, logger *log.Logger) ([]site.Chapter, map[string]int, error)`
  - `func ParseChapterImages(html []byte, chapterURL string) ([]site.ImageRef, error)`
  - `func Slug(mangaURL string) (string, error)`, which takes `<slug>` from `/truyen-tranh/<slug>`.

**Behaviour:**
- **Chapter number:** decode `chapter_num` as `json.RawMessage`, so one odd value can't fail the whole list.
  - A JSON number, or a string that parses as a float, is canonicalised with `strconv.FormatFloat(f, 'f', -1, 64)`, so `12.50` becomes `12.5`.
  - Text, `null` or empty goes through `site.NumberByPosition`.
  - The chapter URL uses the raw value as the site wrote it.
  - Duplicate numbers: the first (newest) wins, and the other is logged as `skipped chapter <url>: number N is already taken by <url>`, as madara does.
- **Chapter URL:** `https://<host>/truyen-tranh/<slug>/chuong-<chapter_num>`. The test asserts that every URL built from `chapters.json` appears as a link in `title.html`.
- **Pages:** image tags inside `div.reading-detail` whose `alt`, normalised to NFC, contains "ảnh số". The URL comes from `data-src`, then `data-sv1`, then `src`, skipping `data:` values. Each image's Referer is `https://<page host>/`.
  - No such images, while `div.reading-detail` is present, returns `site.ErrEmptyChapter`.
  - No `div.reading-detail` returns an error naming the chapter, ending "selectors may need updating".
- **Page-count check:** when the count differs from `pages[url]`, log `warning: <url>: page has N images, chapter list says M`.
- **Search** returns `errors.ErrUnsupported`.

- [ ] **Step 1:** Write the failing tests:
  - `TestListChapters_Numbers`: number and string `chapter_num`, `12.5`, text, and a duplicate. Asserts the folders, order, the clash log, and that no chapter is lost unannounced.
  - `TestListChapters_URLsMatchTitlePage`
  - `TestChapterImages_DataSrcOrder`
  - `TestChapterImages_EmptyIsErrEmptyChapter`
  - `TestChapterImages_NoReadingDetailIsSelectorError`
  - `TestChapterImages_CountMismatchLogged`
  - `TestSlug`
- [ ] **Step 2:** Run the tests and expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/site/...` and expect PASS.
- [ ] **Step 5:** Commit.

### Task B3: Comment reader for comicservice

**Files:** Create `internal/comments/comicservice.go` and `comicservice_test.go`. Touch `scraper.go` only to share helpers.

If B1 found that the comment endpoint takes a JSON body, add `Fetcher.PostJSON(ctx, url string, body any, referer string) (*Response, error)` with a test, and update the fakes.

**Interface:** `func ScrapeComicService(ctx context.Context, chapterURL string, f fetcher.Fetcher) ([]Comment, error)`.

**Behaviour:** it uses the B1 contract.
- It pages up to `maxCommentPages`, stopping at the first empty page, and fetches replies up to `maxReplyPages`, one level deep.
- It fills `Name`, `Level`, `Body` (NFC, with emote placeholders and images resolved as `Scrape` does them), `LikeCount`, `ReplyTo` and `Replies`, in the site's order.
- A chapter with no comments returns an empty slice and no error.

- [ ] **Step 1:** Write the failing tests, all with a fake fetcher serving the B1 fixtures:
  - `TestScrapeComicService_Pages`
  - `TestScrapeComicService_Replies`
  - `TestScrapeComicService_NoComments`
  - `TestScrapeComicService_Renders` (the result passes through `Render`)
- [ ] **Step 2:** Run the tests and expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run the tests and expect PASS.
- [ ] **Step 5:** Commit.

### Task B4a: Comment readers per kind (replaces `NoComments`)

- **Adapter field:** `Adapter.Comments func(ctx context.Context, chapterURL string, f fetcher.Fetcher) ([]comments.Comment, error)`; nil means no comments. `pipeline.Opts.Comments` has the same type.
  - The source sets `comments.Scrape`, madara sets nil, and comicservice (B4b) sets `comments.ScrapeComicService`.
  - `writeComments` calls `opts.Comments`. `SyncComments` mode refuses when it is nil.
- **Delete `NoComments` everywhere:** `main.go:158`, `updateall.go:117`, `pipeline.go:37-40,78,144,334` and `siteresolve.go:34-36,58`.
- **Default flips:** the zero value now means **no comments**.
  - Reword the siteresolve `AGENTS.md` invariant ("zero means comments on").
  - Test edits, named as such in the report:
    - add `Comments: comments.Scrape` to every test `Opts` that expected a comments page by default (`convert_test.go:118,145,162,190`, and every `pipeline_test.go` case that `grep -rn 'wantChapter\|CommentsFilename' internal/pipeline/*_test.go` shows);
    - delete `NoComments: true` from `detect_test.go:49`, `siteresolve_test.go:37`, `updateall_kinds_test.go:40`, `updateall_resolve_test.go:58`, `empty_test.go:58`, `refusal_test.go:60`, `pdf_test.go:114,134`, `convert_test.go:253,301` and `sitecaps_test.go:82,116,140`;
    - turn the adapter assertions in `updateall_kinds_test.go:53,57` and `updateall_resolve_test.go:62` into `Comments == nil` / `!= nil` checks;
    - rename `TestRunResult_NoCommentsPlansNoRenderAndNeverScrapes` to `TestRunResult_NilCommentsPlansNoRenderAndNeverScrapes`.
- **Acceptance:** `grep -rn NoComments --include='*.go' .` returns nothing; the gates are clean.

### Task B4b: The kind, detection, and 403s before the kind is known

- **New kind:** `const KindComicService Kind = "comicservice"`. `For` returns `Site: &comicservice.Site{...}`, `Comments: comments.ScrapeComicService` and `Forbidden: siteresolve.ForbiddenPageHost` (see B4c).
- **Detection:** `Detect` returns comicservice when the HTML contains `ComicService.asmx` or `gOpts.comicSlug`. `register --kind comicservice` works.
- **A 403 before the kind is known:**
  - In `Resolve`, a 403 on an unknown URL returns `fmt.Errorf("%s refused the request (403): set its token with \"downloader set-token %s <value>\", or register it with --kind: %w", host, host, err)`. It still wraps `ErrCloudflareExpired`.
  - The User-Agent heal **stays before `Resolve`** for unknown URLs (`main.go:120`), so a Chrome update is still repaired silently. A heal that ends in `ErrCloudflareExpired` prints the same host-named hint.
  - `runRegister` gets no heal; on a 403 it prints the host-named hint instead of its "refresh cf_clearance … or pass --kind" line.
  - `ErrCloudflareExpired`'s message (`http.go:77`) becomes neutral: `site returned 403 (Cloudflare token expired or missing)`.
  - The `TestForbiddenHint` rewrite (`hint_test.go:16`) is a named test edit.
  - Update the root `AGENTS.md` rule "A 403 before the kind is known…".
- **Tests:**
  - `TestFor_ComicService`
  - `TestDetect_ComicService`, which also asserts that the source and madara fixtures are not detected as comicservice
  - `TestResolve_Unknown403NamesHost`
  - a CLI test that `runRegister` and sync print the host-named hint on a 403 (fake fetcher)

### Task B4c: Per-host tokens, a locked cookie file, and 403 by host

- **`fetcher.SetClearance(path, host, value string) error`:**
  - It sets the `cf_clearance` cookie for host's registrable domain, from `publicsuffix.EffectiveTLDPlusOne` with a leading `.`.
  - It matches existing cookies ignoring a leading `.` and `www.`, and leaves every other cookie and `user_agent` byte-for-byte.
  - `SaveUserAgent` and `SetClearance` both take an exclusive `flock` on `cookies.json.lock`, re-read the file under the lock, and write with `os.CreateTemp` in the same folder plus rename.
  - A missing `cookies.json` is an error that prints the existing cookie-file instructions; it is never created half-empty.
- **`downloader set-token [--out <root>] [--cookies <path>] (<host> | --kind <kind>) <value>`** in `cmd_token.go`.
  - `--kind` takes the host from the registry entries of that kind, finished entries included. It errors when the kind has no entries, or more than one host (listing them, so the owner passes a host instead).
- **What a 403 means:** `Adapter.ForbiddenIsRefusal bool` is **replaced** by `Adapter.Forbidden ForbiddenPolicy`, carried as `pipeline.Opts.Forbidden`, with:
  - `ForbiddenExpiry` (zero value): every 403 is Cloudflare expiry, as the source is today. Its images are on a separate host and must still abort the chapter.
  - `ForbiddenPageHost` (comicservice): a 403 whose request host shares the registrable domain of the entry's **page** URL is expiry. Any other host's 403 is a refusal.
  - `ForbiddenRefusal` (madara): every 403 is a refusal, as today.
- **Where it's applied:** in `RunResult`, beside the existing refusal wrappers.
  - Add `fetcher.ForbiddenOffHost(f Fetcher, pageDomain string) Fetcher`, which passes a 403 through `AsRefusal` unless its URL's registrable domain equals `pageDomain`.
  - The `refusalSite` wrapper applies the same rule to adapter calls.
  - Preflight and the User-Agent heal keep the raw fetcher, so a host with no token, or a domain-move candidate, still reads as Cloudflare. That's what lets the `set-token` hint fire.
  - Registrable domains come from `publicsuffix.EffectiveTLDPlusOne`. For IP hosts, as in httptest, compare the whole host.
- **Docs:** update the root `AGENTS.md` rules "403 = Cloudflare expiry" and "Domain-moved vs token-expired".
- **`forbiddenHint(err error, host string) string`** prints `<host>: token expired or missing — run "downloader set-token <host> <value>"`. The cookie-path variant is deleted.
- **User-Agent healing:** `probesUserAgent` becomes "the kind uses the cookie" (`Forbidden != ForbiddenRefusal`), probing that title's own URL.
- **Tests:**
  - `TestSetToken_OnlyTouchesItsDomain`
  - `TestSetToken_DotAndWwwMatch`
  - `TestSetToken_KindNeedsOneHost`
  - `TestSetToken_MissingFile`
  - `TestCookieFile_ConcurrentWriters`: 20 goroutines alternating `SetClearance` and `SaveUserAgent`; the end file holds every cookie and parses.
  - `TestForbidden_PageHostPolicy`: page host 403 is expiry, CDN 403 is a placeholder.
  - `TestForbidden_SourceImageHostStillExpiry`: a source image on a different registrable domain still aborts the chapter.
  - `TestForbidden_MadaraRefusal`
  - `TestForbiddenHint_NamesHost`

  These tests use a fake transport with real-looking host names, not httptest IPs.

### Task B5: `update-all --kind`, stop per kind, and domain moves per host

**Files:** move `runUpdateAll` and its helpers from `cmd_registry.go` into a new `cmd_updateall.go`. That move is a pure refactor and its own commit. Then modify `internal/pipeline/updateall.go` and its tests.

- **The `--kind` flag:** `update-all --kind <kind>[,<kind>]` sets `UpdateAllOpts.Kinds []siteresolve.Kind`. An empty kind is source. With no `--kind`, every kind runs.
  - The filter applies to `ActiveNames`, the finished-only early return, and the summary.
  - It is not named `--site`, because `discover --site` already means a URL.
- **The unit is (kind, host).** Tokens are per site, and two sites can share a kind, so heal, preflight and stopping all work per **(kind, host) group** of active entries. `FirstSourceEntry` becomes `FirstEntryOfGroup(reg, kind, host)`.
- **User-Agent heal and preflight:** both run once per group whose kind uses the cookie (`Forbidden != ForbiddenRefusal`), against that group's first active entry. Madara gets neither.
  - A Cloudflare result stops only that group.
  - Any other heal error (a 404, a parse error) is logged and stops only that group. It no longer aborts the run.
  - `ErrEncoderMissing` still aborts the whole run.
- **Stop rules:** `abortsRun` is replaced by `stopsGroup(adapter, err) bool`. A Cloudflare 403 on a page host, missing tools (madara: the whole kind), or a domain move without a usable new host stops the remaining entries of **that group only**.
  - `UpdateAllResult.Stopped []StoppedGroup{Kind, Host, Cause, NewHost}` records them. `DomainMoved` and `NewHost` move into it.
  - The CLI prints a `set-token <host>` or domain hint for each stopped group, then the summary, and exits 1 when anything stopped.
- **One shared User-Agent:** if a group's heal would change the User-Agent after another group in the same run healed it to a different value, that second group stops with "tokens from different Chrome versions — run with --kind". The rule is also documented.
- **Domain moves:** preflight per cookie group classifies the failure as "domain moved". `AskDomain(kind, oldHost, cause)`.
  - `--domain` requires exactly one `--kind`. This breaks today's bare `update-all --domain x`; the README says so and shows `--kind source --domain x`.
  - The rewrite matches `kind == K && host == oldHost`.
  - If the candidate host answers 403, the run prints `set-token <newhost> <value>` and "re-run with --kind <kind> --domain <newhost>". The registry is not rewritten, and the kind stops.
  - Update the root `AGENTS.md` "Domain rebrands" section, replacing the manual cookie-domain edit with `set-token`.
- **Tests:**
  - `TestUpdateAll_KindFilter`, including an empty kind counting as source
  - `TestUpdateAll_KindRunIgnoresOtherKinds`: a source host that is unreachable or 403 doesn't affect a comicservice run
  - `TestUpdateAll_ForbiddenStopsOnlyThatGroup`: two comicservice hosts; host Y's 403 doesn't stop host X.
  - `TestUpdateAll_HealOtherErrorStopsGroupOnly`
  - `TestUpdateAll_ConflictingUserAgentStopsSecondGroup`
  - `TestUpdateAll_StoppedReportedAndExit1`
  - `TestUpdateAll_EncoderMissingAbortsAll`
  - `TestUpdateAll_DomainMoveOnlyOldHost`: two comicservice hosts, and only the old one's entries move
  - `TestUpdateAll_DomainMoveNeedsToken`
  - `TestUpdateAll_DomainFlagNeedsOneKind`
  - `TestUpdateAll_ConcurrentKindsKeepBothTouches` (pin)

### Task B6: Docs, owner script, live check, registry (orchestrator)

- [ ] **Step 1:** Update the README (site kinds, `set-token`, `update-all --kind`) and the root `AGENTS.md` (settled rules for 403 per host, comments per kind, one User-Agent, and the index).
- [ ] **Step 2:** Update the owner's own script `~/.local/bin/manga-update`, which is outside the repo, so it takes a site argument that the script maps to a kind, plus an optional new host.
  - The order is: build, then `set-token`, then run. The old binary has no `set-token`.
  - It prompts for that site's token and calls `bin/downloader set-token --kind <kind>`. With a new host it calls `set-token <newhost>` and then `update-all --kind <kind> --domain <newhost>`, because the registry still holds the dead host. The jq replacement goes.
  - It checks the token age only for that domain's cookie.
  - It builds to a per-site temporary name before the `mv`, and blocks only a running `update-all` of the same kind.
  - It runs `update-all --kind <kind>`.
  - It no longer mentions MCP.
- [ ] **Step 3:** Run a live check on a throwaway root with a fresh token: `sync-manga --to 2` on one comicservice title.
  - Expect 2 chapters, every page AVIF, one comments page per chapter, and the kind stored as comicservice.
  - Then run `update-all --kind comicservice` on that root: 0 new chapters, status ok.
- [ ] **Step 4:** In the real registry, register the owner's already downloaded comicservice title with `register --kind comicservice "<title>" <url>`, then `finish "<title>"`. Check it with `downloader list`.
- [ ] **Step 5:** Delete the throwaway root and the capture files. Push PR B and open it, without merging.
