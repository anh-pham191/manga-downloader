# downloader

A small Go CLI that mirrors a manga from a manga site (three kinds are
supported, most behind Cloudflare) to local disk for offline reading.
Each manga becomes one `<Manga Name>.cbz` archive holding a folder per
chapter of zero-padded AVIF pages, with the chapter's reader comments
as its last page on the one kind of site whose comments it reads.
Re-runs read the archive to see which chapters it already holds and
fetch only the rest.

```text
~/Documents/Manga/
└── <Manga Name>.cbz
    ├── chap-0001/
    │   ├── 001.avif
    │   ├── 002.avif
    │   └── zzz-comments.avif
    ├── chap-0002/
    └── …
```

---

## Why it works the way it does

The original source site, like the comicservice sites, sits behind
Cloudflare's "Verify you are human" challenge. Programmatic browsers can't reliably solve it — the
challenge fingerprints automation in subtle ways that strip every
chromedp/Selenium trick we tried.

Rather than fight that, the tool takes the obvious shortcut: **you
solve the challenge once, in your real browser**, copy the
`cf_clearance` cookie and your User-Agent into a JSON file, and the
downloader hands them to a normal `net/http` client for everything
that follows. Each Cloudflare site has its own `cf_clearance`. The
cookie typically lasts a few hours; when it expires, you set a fresh
one with `downloader set-token` and re-run with `--resume`.

This is dramatically simpler than headless-browser approaches and is
the only path that survived contact with Cloudflare in practice.

---

## Supported sites

Three kinds of site are supported. The kind is detected from the manga
page the first time you sync a URL, and stored in the registry entry
(`"kind"`), so later runs never fetch the page just to tell.

- **The original source site** (`source`, stored as an empty kind):
  page images, reader comments, and the Cloudflare cookie described
  above.
- **Sites on the "ComicService.asmx" comic platform**
  (`"kind": "comicservice"`): page images listed by the platform's
  chapter service. Every page needs that site's own `cf_clearance`.
  Images come from a separate image host; a 403 from it becomes a
  placeholder page, not a token error. These sites have no comments
  page this tool reads, so their chapters have no `zzz-comments` page
  and `sync-comments` does nothing.
- **Sites on the WordPress "Madara" manga theme** (`"kind": "madara"`).
  A chapter is either the theme's page images or a Google Drive PDF,
  which is usually a whole volume. Volume N is stored as
  `chap-000N`, the same layout as chapters, and its pages are taken
  from the PDF (the original JPEGs where that is faithful, otherwise a
  150 dpi render) and stored as AVIF like any other page. These sites
  have no comments page this tool can read, so their chapters have no
  `zzz-comments` page and `sync-comments` does nothing.

A Drive file that Google refuses to serve (quota exceeded, permission,
virus-scan page that leads nowhere) fails only that chapter, which is
retried on the next run. It is never reported as a Cloudflare expiry.

The cookie file is still required for every run, even when only
Madara sites are registered; their requests simply carry no matching
cookie.

Tokens are per site: the cookie file holds one `cf_clearance` per
registrable domain (`www.example.com` and `example.com` share one) and
a single `user_agent`. Copy every token from the same browser, so they
all match that one User-Agent.

---

## Install

Requirements:

- Go 1.21 or newer
- `avifenc`, the AVIF encoder from libavif (`brew install libavif`).
  Every page is stored as AVIF, so a sync with work to do stops
  before downloading any pages if `avifenc` is missing.
- poppler (`brew install poppler`), only for Madara sites that publish
  PDFs: `pdfinfo`, `pdfimages`, `pdftoppm` and `pdftotext`. A sync of
  such a site stops before downloading any pages if they are missing;
  the original source site does not need them.
- macOS, Linux, or Windows — only macOS is exercised; the code uses
  no platform-specific APIs.

```sh
git clone https://github.com/<your-username>/downloader.git
cd downloader
go build -o bin/downloader .
```

The output is a single ~10 MB static binary at `bin/downloader`.

---

## First-time setup: cookies

1. **Open the manga URL** in Chrome, Safari, or Firefox.
2. **Solve the Cloudflare checkbox** if it appears.
3. **Copy `cf_clearance`** — DevTools (Cmd+Opt+I on macOS) →
   *Application* tab → *Cookies* → the source site → click
   `cf_clearance` → copy the *Value*.
4. **Copy your User-Agent** — DevTools → *Console* → type
   `navigator.userAgent` → press Enter → copy the printed string.
5. **Save them as JSON** at:

   - macOS: `~/Library/Application Support/downloader/cookies.json`
   - Linux: `~/.config/downloader/cookies.json`
   - Windows: `%AppData%\downloader\cookies.json`

   ```json
   {
     "user_agent": "Mozilla/5.0 …(paste exactly)…",
     "cookies": [
       {
         "name": "cf_clearance",
         "value": "PASTE_VALUE_HERE",
         "domain": ".example.com"
       }
     ]
   }
   ```

   You can also pass an explicit path via `--cookies <path>`.

If the file is missing the binary prints these instructions and
exits with code 2.

Once the file exists, add or replace a site's token with `set-token`
instead of editing the JSON:

```sh
bin/downloader set-token example.com "<cf_clearance value>"   # by host
bin/downloader set-token --kind comicservice "<value>"        # host taken from the registry
bin/downloader set-token example.com -- "-value-with-dash"   # "--" before a value starting with "-"
```

`--kind` works when that kind's registry entries are all on one site.
The token is stored for the host's registrable domain, replacing any
older token for it or its subdomains, and is never printed.

---

## Usage

Three subcommands, all operating against `<--out>/<name>.cbz`:

```sh
bin/downloader sync-manga    [flags] <manga-url>   # new chapters + comments
                                                   # AND backfill missing comments
bin/downloader resume        [flags] <manga-url>   # new chapters + comments only
bin/downloader sync-comments [flags] <manga-url>   # backfill comments only (no new chapters)
```

The archive is the only persistent state — no per-chapter folders or
`.done` markers stay on disk. A scratch directory at
`<out>/.<name>.scratch/` is used during a run and deleted on clean
exit; partial work survives a kill via per-chapter `.ok` markers.

Concurrent runs against the same archive are prevented by a file
lock at `<out>/<name>.cbz.lock`.

Flags:

| Flag | Default | Notes |
|---|---|---|
| `--out` | `~/Documents/Manga` | Root for all `<name>.cbz` archives |
| `--name` | URL slug | Pass `--name "Friendly Title"` to control the filename |
| `--concurrency` | `4` | Chapters in flight; drop to 2 if you get rate-limited |
| `--from N` / `--to M` | none | Inclusive range filter (applies to image download in `resume` / `sync-manga`; ignored by `sync-comments`) |
| `--refresh-comments` | off | `sync-comments` only: re-scrape and **replace** comments on **all** archived chapters, not just those missing comments. Warned and ignored in other modes. |
| `--cookies` | platform default | Path to the cookie JSON file |
| `--verbose` | off | Per-chapter progress to stderr |

Common recipes:

```sh
# Fresh archive: download every chapter + comments
bin/downloader sync-manga --name "Friendly Title" "<manga-url>"

# Resume after a Cloudflare expiry — already-archived chapters are skipped
bin/downloader resume "<manga-url>"

# Backfill comment pages onto an existing archive (no new chapters)
bin/downloader sync-comments "<manga-url>"

# Re-scrape comments (up to 5 pages) and REPLACE them on EVERY archived
# chapter — use as a one-off after the comment-page depth changed
bin/downloader sync-comments --refresh-comments "<manga-url>"

# Be polite on a small laptop / flaky connection
bin/downloader sync-manga --concurrency 2 --verbose "<manga-url>"
```

## Keeping everything up to date

The downloader remembers where each archive came from in
`~/Documents/Manga/.registry.json`. Every successful `sync-manga` or
`resume` records the URL automatically.

    downloader list                  # what is registered, and when it last synced
    downloader update-all            # resume every registered manga (new chapters only)
    downloader update-all --kind comicservice   # …only one kind of site (comma-separate several)
    downloader set-token HOST VALUE  # store a fresh cf_clearance for one site
    downloader register "Name" URL   # add or fix one entry by hand (kind of site detected from the page)
    downloader register --kind madara "Name" URL   # …or set the kind yourself, with no request
    downloader discover              # for archives with no entry: search the site and print candidate URLs
    downloader finish "Name"         # completed series: update-all skips it (no network request)
    downloader unfinish "Name"       # series resumed: poll it again
    downloader pack-pages --name "Name" --pages DIR   # pack chapters collected by hand (see below)

`update-all` works one site at a time: entries of one kind on one host
form a group (a host with and without `www.` is one group). Before downloading, each group on a Cloudflare site gets
its User-Agent checked and its first entry probed. A problem stops only
that group, the run prints what to do for each stopped group (for an
expired token, the `downloader set-token <host> <value>` to run), and
the exit code is 1. Token stops are printed last, so the last lines of
a log name the 403. If two sites' tokens came from different browser
versions, the second stops with "tokens from different Chrome versions
— run with --kind"; update each kind in its own run. Runs limited to
different kinds (`--kind source` and `--kind comicservice`) can run at
the same time.

If a site changes domain, `update-all` detects that the old host is
unreachable (DNS / connection / TLS failure, **not** a Cloudflare 403)
and asks for the new host, then rewrites the entries of that kind on
that host only. Non-interactive: `downloader update-all --kind source
--domain newhost.com`. `--domain` needs exactly one `--kind`; a bare
`update-all --domain newhost.com` is refused. It answers only the first
unreachable host of that kind; any other unreachable host of the kind
stops with the hint to re-run with its own `--domain`. If the new host answers
403, nothing is rewritten: set its token with `set-token`, then re-run
with the same `--kind` and `--domain`.

A Cloudflare 403 on the original source site or on a comicservice
site's pages is that site's token expiring, stops that site's group,
and never triggers the domain prompt. A 403 from a Madara site is that
site refusing, never token expiry: a refused image becomes a
placeholder page, a refused chapter page fails that chapter, a refused
chapter list fails only that entry, and the message says the site
refused rather than asking for a new cookie.

## Packing pages collected by hand

When a chapter can only be found by hand — saved from a browser, or
recovered from a web archive — `pack-pages` stores it in the library
archive the same way a downloaded chapter is stored:

    downloader pack-pages --name "Sample Manga" --pages ~/Downloads/sample [--out ROOT] [--from N] [--to M]

`--pages` holds one folder per chapter, named `chap-NNNN` or
`chap-NNNN-N` for a half chapter (`chap-0046-5` is chapter 46.5). The
page images inside (`.jpg`, `.jpeg`, `.png`, `.webp`) are read in file
name order, with numbers compared by value (`2.jpg` before `10.jpg`),
converted to AVIF and stored as `chap-NNNN/001.avif` on. Other files
are ignored, except an optional `comments.json` and the comment images
it names:

```json
[
  {"page": 0, "name": "Reader", "body": "Comment on the whole chapter",
   "media": ["sticker.png"],
   "replies": [{"name": "Other reader", "to": "Reader", "body": "A reply",
                "media": ["photo.jpg"]}]},
  {"page": 3, "name": "Reader", "body": "Comment on page 3"}
]
```

Each page's comments (`page` N) become a comments page of their own,
headed "Bình Luận trang N", stored right after that page as
`chap-NNNN/00N_comments.avif`, so a reader shows page 3, its comments,
then page 4. The chapter's own comments (`page` 0) become its
`zzz-comments` page at the end. A page or chapter with no comments gets
no comments page. Comments for a page past the last one follow the last
page, with a warning. `media` names image
files in the chapter folder (`.jpg`, `.png`, `.gif`, `.webp`) attached
to a comment or reply; each is drawn as a still (a GIF's first frame)
below its text, scaled down to at most 220 px tall and the text
column's width, never enlarged. A file named as media is never packed
as a page. A media file that is missing or not a readable image is
left out with a warning; it does not fail the chapter. Emoji and
symbols such as ❤ and ⭐ are drawn from Twemoji; characters neither
the fonts nor Twemoji can draw are dropped rather than drawn as boxes.

A chapter already in the archive is never replaced: it is listed as
skipped and left as it is. A chapter with a page that is not a readable
image, or a `comments.json` that does not parse, is listed as failed and
not packed, and the exit code is 1. Folder names follow the archive's
existing width. When nothing is packed, the archive is not touched (or
created). The output lists each group:

A chapter with comments on pages 1 and 3 and on the chapter is stored
as `001.avif`, `001_comments.avif`, `002.avif`, `003.avif`,
`003_comments.avif`, `zzz-comments.avif`.

    packed 2: [chap-0045 chap-0046-5]
    already in the archive, skipped 1: [chap-0044]
    failed 1: [chap-0047]

## Missing images

Source pages sometimes reference an image on a host that no longer
exists. Rather than failing the chapter forever, the downloader writes
a placeholder page ("Image N missing", with the host and reason) in
that slot and archives the chapter as complete. The run log and the
`update-all` summary report how many placeholders were written.

A chapter the site lists but has not filled in yet (its page holds no
image and no embedded frame at all) is skipped with a warning, not
failed: nothing is archived for it, the run still exits `0`, and the
next run tries it again. The `update-all` summary counts these as empty chapters. A
Madara chapter whose page has image or frame tags the downloader cannot
read a page from fails instead, with an error naming the chapter URL
("selectors may need updating"), so it is never silently skipped.

Exit codes:

- `0` — every chapter downloaded
- `1` — at least one chapter failed; rerun with `--resume`
- `2` — setup error (bad URL, missing cookies, etc.)

---

## Behaviour notes

- **Atomic writes**: each image is written to `NNN.ext.part` and
  renamed only on success. A crash mid-download never leaves a
  half-written file.
- **`.done` sentinel**: only written after every image in a chapter
  is on disk. `--resume` looks for this file, not for image counts.
- **Retries**: each request retries 3× with exponential backoff on
  429, 5xx, and dial errors. 403 is not retried: on the source site,
  and on a comicservice site's own pages, it is Cloudflare expiry,
  surfaced immediately; from a comicservice image host or a Madara
  site it is that site's refusal.
- **Politeness**: 200–500 ms jitter between successful requests.
- **AVIF pages**: every page is converted to AVIF (`avifenc -q 50
  -s 6`) before the chapter is staged, whatever format the source
  served. GIF pages keep their first frame only. Bytes that are not a
  readable image are replaced by a notice page, like a missing image;
  a readable image the encoder rejects stays in its original format,
  and so does a very large page (over 16384 px on a side, such as a
  long comments page).
  A chapter in which no image is readable fails and is retried.
- **Comments** (original source only): each chapter's top-level
  comments are scraped (up to 5 pages, stopping early on the first
  empty page), with their replies,
  and rendered into a `zzz-comments.avif` page inside the chapter
  folder. New chapters get comments automatically; to refresh comments
  on chapters already in the archive, use
  `sync-comments --refresh-comments`, which replaces the existing
  comments page rather than duplicating it.

---

## Cookie expiry mid-run

For long mangas the cookie may expire before the run finishes. If
you see this on stderr:

```
chap N: list images: fetch chapter page: site returned 403 (Cloudflare token expired or missing)
example.com: token expired or missing — run "downloader set-token example.com <value>"
```

…just copy a fresh `cf_clearance` from the same browser tab, run
`downloader set-token <host> <value>`, and re-run with `--resume`. Already-downloaded chapters are
skipped instantly.

If a fresh cookie is *also* rejected, the site may have changed
domain (these aggregators rebrand periodically). Update the URL you
pass, run `downloader set-token <new-domain> <value>`, and rewrite the
cached chapter URLs on disk:

```sh
find ~/Documents/Manga -name .chapters.json -exec \
  sed -i '' 's/<old-domain>/<new-domain>/g' {} +
```

---

## Packaging into `.cbz`

After downloading, run `./package-cbz.sh` to bundle each manga
folder into a single `.cbz` (Comic Book Zip) file readable by any
comic reader. Defaults to walking `~/Documents/Manga`; pass a
different root as the first arg.

```sh
./package-cbz.sh                    # walks ~/Documents/Manga
./package-cbz.sh /path/to/manga     # custom root
```

**Adding new chapters to an existing `.cbz`:**

When you re-run the downloader for an ongoing manga, download with
`--resume` as usual, then re-run `package-cbz.sh`. It uses
`zip -u` (update mode) which only appends the new chapter folders
to the existing archive — no unzip/rezip required, so even a 6 GB
archive only takes seconds to update.

The script excludes downloader bookkeeping files (`.done`,
`.chapters.json`, `.DS_Store`) so the archive is just images.

---

## Project layout

```
downloader/
├── main.go                         # flag parsing, wiring, exit codes
├── package-cbz.sh                  # post-download CBZ packaging
├── status.sh                       # quick "what's the run doing" check
├── PLAN.md                         # design + acceptance criteria
├── AGENTS.md                       # context for future agents
└── internal/
    ├── fetcher/                    # cookies + retries + jitter
    ├── siteresolve/                # site kind → adapter; detection
    ├── site/
    │   ├── site.go                 # Site interface
    │   ├── source/                 # selectors for the original source site
    │   ├── madara/                 # Madara theme sites
    │   └── comicservice/           # "ComicService.asmx" platform sites
    ├── gdrive/                     # shared Google Drive file download
    ├── pdfpages/                   # PDF → page images (poppler)
    ├── pageformat/                 # pages → AVIF
    ├── pipeline/                   # plan, fetch, convert, stage; update-all
    ├── packpages/                  # pack-pages: hand-collected chapters → archive
    └── downloader/                 # one chapter: images or PDFs → files
```

The `Site` and `Fetcher` interfaces are deliberate seams: parsing is
unit-tested with checked-in HTML fixtures, orchestration is
unit-tested with a fake `Fetcher`. Adding another kind of site is a
new package under `internal/site/` plus its kind in
`internal/siteresolve/`.

## Tests

```sh
go test ./...
go vet ./...
gofmt -l .
```

The parser tests use synthetic HTML fixtures in
`internal/site/source/testdata/`. If the source site's HTML changes,
those tests fail red — update the selectors in
`internal/site/source/site.go` and the fixtures together.

---

## Limitations / non-goals

- **Three kinds of site**: the original source, Madara theme sites
  and comicservice sites. `discover` (title search) works only on the
  original source, and only the original source has comments pages.
- **Drive downloads are held in memory** and share the fetcher's
  90-second per-attempt timeout, so a very large volume on a slow
  link can fail every attempt.
- **No CBZ during download** — output is plain folders; use
  `package-cbz.sh` afterwards.
- **No watch mode** — re-run when new chapters drop.
- **No GUI** — CLI only.

---

## Licence

MIT. Use it for your own archive of titles you have legitimate
access to. Don't redistribute downloaded content.
