# Second source: Madara sites with PDF volumes

## Goal

`sync-manga <url>` downloads every chapter of a title from a second
kind of site. These sites run on the WordPress "Madara" manga theme
and publish each volume as one PDF on Google Drive. The result is the
same `.cbz` as today: `chap-NNNN/NNN.avif` pages, picked up later by
`update-all`.

The existing source keeps working unchanged.

The repo is public, so no site names, hosts or titles appear anywhere
in code, docs, fixtures or commits. Fixtures use `example.com` and
"Sample Manga".

## Observed site contract (probed 2026-12-17)

- **Platform markers.** The manga page holds Madara markers:
  `wp-manga` classes, a `"manga_id":"<id>"` JS variable, and
  `div.reading-content` on chapter pages. A plain request got through
  Cloudflare with no cookie.
- **Chapter list.** It is not in the page HTML (only the first and last
  links are). It comes from `POST <manga-url>ajax/chapters/` with an
  empty body and `X-Requested-With: XMLHttpRequest`. The response is
  HTML with `li.wp-manga-chapter > a[href]`, newest first. Most chapter
  slugs end in a number (`tap-12`), giving chapter Number `"12"`. Some
  titles have numberless slugs: every chapter named (`<title>-name-a/`),
  or one extra (`side-story/`) among numbered ones.
- **Chapter content.** `div.reading-content` holds one of:
  `<iframe src="https://drive.google.com/file/d/<ID>/preview…">`;
  standard Madara `img.wp-manga-chapter-img` tags; or plain `<img>`
  tags in `div.page-box` wrappers (WebP, plain `src`, no special
  headers). Support all three.
- **Drive download.**
  `https://drive.google.com/uc?export=download&id=<ID>` answered 200
  with `Content-Disposition: attachment; filename="….pdf"` (29 MB).
  Larger files are known to answer with an HTML virus-scan warning
  holding a form (action `https://drive.usercontent.google.com/download`,
  hidden `id`, `export`, `confirm`, `uuid`) that must be submitted.
  Quota or permission refusals answer with an HTML page or a 403.
- **PDF.** There is one embedded JPEG per page (195 pages, 195 DCT
  images, no fonts). `pdfimages -j` extracts the original JPEGs.
- **Comments.** These use Disqus and are not scraped.

## Decisions (user-confirmed)

| Topic | Decision |
|---|---|
| Base | Branch from `main`, after the AVIF change (#14) merged. |
| Layout | Volume N is stored as `chap-000N`, the same layout as today. |
| PDF pages | Shell out to poppler's `pdfimages` (`brew install poppler`). Fall back to `pdftoppm` rendering for any page that isn't exactly one image. |
| Comments | None for this source. Comments become a per-site capability. |

## What this replaces

- **Six hard-coded `&sourcesite.Site{Fetcher: f}`** (`main.go`,
  `cmd_registry.go` ×2, `internal/mcp/sync.go` ×2,
  `internal/downloader/images.go`) are replaced by one resolver.
  `internal/downloader/images.go` stops constructing a site and takes
  the `site.Site` it is given.
- **The unconditional `comments.Scrape` in `pipeline.executeTask`** is
  replaced by a per-site capability. Today every task scrapes comments
  with the current source's endpoint.
- **`UpdateAllOpts.Site` (one site for every entry)** is removed.
  `UpdateAllOpts.Resolve` gives every entry its adapter (default
  `siteresolve.For` on the entry's kind), and the preflight probes the
  first source entry through it.
- **`Registry.RewriteHost` and the interim `RewriteHostFrom`** are
  replaced by `Registry.RewriteHostWhere(newHost, match)`; a domain
  move rewrites every source entry and no other kind.

Nothing is left behind. No follow-up is expected beyond those listed
at the end.

## Design

### 1. Site kinds and the resolver: new package `internal/siteresolve/`

```go
type Kind string // "" or "source" (the existing site), "madara"

type Adapter struct {
    Site       site.Site
    Kind       Kind
    NoComments bool         // zero value: comments on
    Preflight  func() error // extra tool check; nil means none
}

func For(kind Kind, f fetcher.Fetcher, logger *log.Logger) (Adapter, error) // unknown kind is an error
func Resolve(ctx context.Context, f fetcher.Fetcher, logger *log.Logger,
    reg *registry.Registry, name, mangaURL string) (Adapter, error)
func Detect(html []byte) Kind // `wp-manga` class token -> "madara", else "source"
func Stored(kind Kind) string // "" for the source, so the field stays omitted
```

- The empty kind means the existing source, so old registry entries
  keep working with no migration.
- `Resolve` uses the registry entry's kind when the entry's URL equals
  the one given; otherwise it fetches the page once and runs `Detect`.
  A failed fetch is an error, never a guess. `sync-manga`, `resume`,
  `sync-comments` (CLI and MCP) and `register` go through `Resolve`;
  `update-all` reads each entry's kind through `For`.
- The kind is persisted in the registry entry (optional `kind` field,
  omitted when empty), and only ever against the URL it was detected
  from: `recordURL` sets it on an existing entry only when the stored
  URL is the resolved one.
- `logger` is handed to the adapter (`madara.Site.Logger`) so chapter
  notes reach the user in real runs. The CLI, `update-all` and the MCP
  server pass theirs.
- `internal/siteresolve/AGENTS.md` states that site names never appear
  here: kinds are platform names, never hosts.

### 2. Per-site comments

- `pipeline.Opts` gains `NoComments bool` and `Preflight func() error`,
  set from the adapter.
- `executeTask` scrapes and renders comments only when `NoComments` is
  false.
- `Plan`, when comments are off, plans no `Render` tasks. Treat every
  archived chapter as having comments.
- `sync-comments` on a comments-less site logs "this site has no
  comments" and does nothing.
- The MCP `sync-comments` tool and `--refresh-comments` behave the same
  way.

### 3. Madara adapter: new package `internal/site/madara/`

- `ListChapters(ctx, mangaURL)`: `Fetcher.Post` to
  `<mangaURL with trailing slash>ajax/chapters/` with an empty form.
  Parse `li.wp-manga-chapter > a`. Number = the trailing
  `([0-9]+(?:[.-][0-9]+)?)` of the slug, normalised the way `layout`
  expects (`"12"`, `"12.5"`). Sort ascending and dedupe URLs. When two
  URLs share a number, the first (newest) wins and the other is logged.
  - No chapter is dropped for lacking a number. Counting from the oldest
    (the list reversed): a title with no slug numbers is numbered
    `"1".."N"`; in a numbered title each numberless chapter is `"0.K"`,
    so it sorts before chapter 1 and never collides with a later one.
    Each is logged as `numbered by position: <url> -> <n>`. Positions
    are stable only because sites append new chapters.
  - Check whether `fetcher.Post` can send the `X-Requested-With`
    header. If the endpoint needs it and `Post` can't send it, add an
    optional header field to `fetcher.Request`; that is the only
    fetcher change.
- `ChapterImages(ctx, chapter)`: GET the chapter page and read
  `div.reading-content`.
  - A Drive iframe gives a single `ImageRef{URL: drive file URL,
    Kind: site.KindPDF}`. Iframes are checked first.
  - Otherwise `img.wp-manga-chapter-img` tags give one `ImageRef` per
    image; with none of those, every `<img>` in `div.reading-content`
    (the `div.page-box` layout), in document order. The URL is the
    first non-empty of `data-src`, `data-lazy-src`, `src`, trimmed and
    absolute; `data:` URIs and repeated URLs are skipped; the chapter
    is the Referer.
  - Drive iframes with theme page images, or no pages at all, give an
    error naming the chapter.
- `Search`: returns an "unsupported for this site" error (the
  `discover` command uses search). Out of scope.
- `site.ImageRef` gains `Kind` (`KindImage` is the zero value, then
  `KindPDF`). Existing adapters need no change.

### 4. Drive download: new package `internal/gdrive/`

- `FileID(url string) (File, bool)` parses `/file/d/<ID>/` and
  `?id=<ID>` into `File{ID, ResourceKey}` (the `resourcekey` query
  value, needed for some older shared files).
- `Download(ctx, f fetcher.Fetcher, file File) ([]byte, error)`:
  1. GET `uc?export=download&id=<ID>`.
  2. If the body starts with `%PDF`, return it.
  3. If the body is the virus-scan warning, parse the form's action and
     hidden inputs, GET the action with them, and expect `%PDF`.
  4. Anything else (quota exceeded, permission or not-found page,
     another HTML page) is `ErrDriveRefused`, with a short reason taken
     from the page title.
  5. **A `fetcher.ErrCloudflareExpired` from a Drive host is mapped to
     `ErrDriveRefused`.** The fetcher turns every 403 into a Cloudflare
     expiry, and that must not abort a run for a Drive refusal. A
     refusal is a chapter failure, so the chapter has no `.ok` and is
     retried on the next run.

### 5. PDF pages: new package `internal/pdfpages/`

- `CheckTools() error`: `pdfimages` and `pdftoppm` must be on PATH,
  otherwise `ErrToolsMissing` ("brew install poppler").
- `Extract(ctx, pdfPath, destDir string, firstIndex int) (int, error)`:
  1. `pdfimages -list` maps images to pages.
  2. A page with exactly one image: `pdfimages -f N -l N -all`, which
     keeps the original JPEG, PNG or JP2 bytes.
  3. Any other page: `pdftoppm -r 150 -png -f N -l N`.
  4. Pages are named `layout.ImageName(firstIndex+i, ext)` in page
     order.
  5. Returns the page count. Zero pages is an error.
  - Run each page's commands in order, but extract in bulk when every
    page is single-image (one `pdfimages -all` call, then rename). The
    common case must not run 200 processes.
- `pageformat.ConvertDir` then turns the pages into AVIF as for any
  chapter. JP2 is not in pageformat's sniff list. If it appears,
  `pdftoppm` is used for that page instead (state this in the package
  AGENTS.md).

### 6. Wiring

- `downloader.FetchChapterImages(ctx, s site.Site, chapter, destDir,
  f)` takes the site.
  - For a `KindPDF` ref: write the Drive bytes to a temp file in
    `destDir`'s parent scratch area, `pdfpages.Extract` into `destDir`,
    then remove the temp file.
  - A Drive refusal or extraction failure fails the chapter. It is not
    a per-image placeholder, because one PDF is the whole chapter.
- `pipeline.Run` preflight: `Opts.Preflight` (the Madara adapter's
  `pdfpages.CheckTools`) runs once before downloading any pages. The
  MCP server maps `pdfpages.ErrToolsMissing` to `TOOLS_MISSING`, as it
  maps the encoder to `ENCODER_MISSING`.
- The CLI (`main.go`), `cmd_registry.go` (`update-all`, `register`,
  `discover`) and `internal/mcp/sync.go` get the adapter through
  `siteresolve`.
  - `register` takes an optional `--kind`, which makes no request.
    Without it, `Resolve` detects the kind with one GET of a new or
    changed URL (cookie file needed). A changed URL never keeps the old
    URL's kind.
  - `discover` stays on the existing source.
- `UpdateAll`:
  - Builds each entry's adapter from its kind via `Resolve` (default
    `siteresolve.For` with the run's fetcher and logger).
  - The User-Agent and domain-move probes use the first active source
    entry; with none, no probe runs. A domain move rewrites every
    source entry's host and leaves Madara entries alone.
  - Abort rules per kind: a missing AVIF encoder stops the run; a 403
    (`ErrCloudflareExpired`) stops it only on a source entry, since the
    cookie is for that site, and fails just that entry on any other
    kind; a missing poppler (`ErrToolsMissing`) fails only the entries
    that need it.
  - The cookie file stays required, as today. Madara requests simply
    carry no matching cookie.

### 7. Docs

- `README.md`: supported sources described generically, the `poppler`
  requirement, volumes stored as `chap-NNNN`, and no comments for PDF
  sites.
- `AGENTS.md`: a folder index entry for `internal/siteresolve/AGENTS.md` and
  `internal/site/madara/AGENTS.md`. Update "Architecture seams" (the
  resolver, `ImageRef.Kind`, per-site comments) and "Known limitations".
- The package AGENTS.md files hold their own invariants and traps:
  - Drive 403 is not Cloudflare.
  - Chapter numbers come from slugs, else from position (logged).
  - JP2 falls back to `pdftoppm`.

## Implementation units

1. **U1 (first, alone; pure refactor, no behaviour change):** sections
   1, 2 and 6 for the existing source only.
   - Covers `internal/siteresolve` with only the `source` kind,
     `Opts.NoComments`, the `Plan` change, `FetchChapterImages` taking a
     site, the six call sites, the registry `kind` field, and
     `UpdateAll` per-entry adapters.
   - Existing tests stay green **with unchanged bodies**. Signature-only
     edits (a new parameter) are allowed and must be named.
   - New tests: `siteresolve.For` and the registry round trip of `kind`,
     including an old entry with no kind.
2. **U2, U3 and U4 in parallel after U1, each owning only its
   package:**
   - **U2:** `internal/site/madara` plus `site.ImageRef.Kind` (plus the
     fetcher header field if needed).
   - **U3:** `internal/gdrive`.
   - **U4:** `internal/pdfpages`.
   - Each unit tests its own package only.
3. **U5:** wire U2–U4 in.
   - Covers `siteresolve` Madara kind plus `Detect`, the downloader PDF path,
     the preflight, the MCP code, update-all domain handling per kind,
     and docs.
   - Runs the full gates once at the end.
4. **Review:** an independent code review of the branch diff.
5. **Live check (orchestrator, after review):** `sync-manga --to 1`
   against the real title into a throwaway output root. Check the
   pages and the AVIF output, then delete it. Then the real download
   into `~/Documents/Manga`.

## Tests (written first in each unit)

- **`madara`:** synthetic fixtures (`example.com`) for:
  - the AJAX chapter list, including duplicates, a number clash, a slug
    with no number and fractional numbers;
  - a title whose slugs are all names (numbered `1..N`), and a numbered
    title with numberless extras (`0.K`), with their folder names;
  - a Drive-iframe chapter page;
  - an image chapter page, and a `div.page-box` page of plain images;
  - a page with neither, and one with both.
  A fake fetcher asserts the POST URL.
- **`gdrive`:** fake-fetcher tests for:
  - direct PDF bytes;
  - the warning form leading to PDF bytes (the form fields are
    forwarded);
  - a quota HTML page, giving `ErrDriveRefused`;
  - a 403 surfaced as `ErrCloudflareExpired`, which maps to
    `ErrDriveRefused`;
  - `FileID` parsing.
- **`pdfpages`** (skipped when poppler is missing):
  - a synthetic two-page PDF built in the test (`pdftoppm` can't
    create PDFs; build a minimal PDF with embedded JPEGs in Go, or
    check in a tiny generated fixture made from synthetic images) is
    extracted to `001.jpg` and `002.jpg`, byte-identical to the
    embedded JPEGs;
  - a page with two images is rendered with `pdftoppm`;
  - a corrupt PDF gives an error.
- **`siteresolve`:** `Detect` on synthetic Madara and non-Madara HTML.
  `For` with an unknown kind gives an error. `Resolve` trusts a
  matching registry entry, detects with one GET otherwise, and errors
  on a failed GET. The logger reaches the Madara adapter.
- **`pipeline`:**
  - a comments-less adapter plans no `Render` tasks and never calls the
    comments endpoint;
  - a `KindPDF` chapter, through fake site, fetcher and PDF bytes, ends
    as `.avif` pages plus `.ok`;
  - a Drive refusal fails the chapter with no `.ok`.
- **`registry`:** the kind round-trips; an old JSON with no kind reads
  as the existing source; `RewriteHostWhere` rewrites only matched
  entries, all or nothing.
- **CLI:** `register` detects (fake fetcher, no network), keeps the
  stored kind for an unchanged URL with no request, replaces it for a
  changed URL, and honours `--kind` with no request; `recordURL` never
  stores a kind against another URL.

## Verification

- `go build ./... && go test -count=1 ./... && go vet ./... && gofmt -l .`
  are clean with avifenc and poppler installed (no skips).
- Live smoke test (`--to 1`, throwaway root):
  - the volume has the expected page count (195 for volume 1);
  - every page is `.avif`;
  - there is no comments page;
  - the registry entry has `"kind":"madara"`.
- `update-all` on a registry holding both kinds handles both (checked
  on the live library after the real download).

## Risks

| Risk | Mitigation |
|---|---|
| Drive quota for a busy file | `ErrDriveRefused` fails only that chapter, and the next run retries it. |
| A Drive 403 read as Cloudflare expiry | Mapped in `gdrive` (section 4 step 5), with a test. |
| The site later turns on a Cloudflare challenge | The existing cookie and UA mechanism applies unchanged. |
| Very large PDFs held in memory | The fetcher returns whole bodies. Volumes are about 30 MB. Accepted, and noted as a follow-up if volumes over 500 MB appear. |
| A large volume on a slow link | Drive downloads share the fetcher's 90 s per-attempt timeout, so such a volume fails every attempt. Accepted for now; follow-up below. |
| Position-numbered chapters shift | Only if a site inserts a numberless chapter among older ones rather than appending. Every position number is logged. |
| JP2 or vector pages | Rendered with `pdftoppm`. |
| Site names leaking into the public repo | Kinds are platform names only. The reviewer greps the diff. |

## Follow-ups (not in this change)

- Make the cookie file optional for sites that need no Cloudflare
  cookie.
- Stream large Drive downloads to disk instead of memory, with a
  longer timeout than the fetcher's 90 s per attempt.
- `discover` (search) for Madara sites.
