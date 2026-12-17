# Store pages as AVIF

## Goal

Every page the downloader writes into a `.cbz` is AVIF. That covers
images, missing-image notices, and the rendered comments page. The
existing library is converted once, and new chapters never need
converting again.

A spike on two titles (lightest and heaviest pages per byte) measured
AVIF at `avifenc -q 50 -s 6` at 25–45% of the original size. A blind
A/B review at 100% crops found no visible difference on a laptop or
a phone. The user has confirmed AVIF reads in Komga.

## Decisions (user-confirmed unless marked otherwise)

| Topic | Decision |
|---|---|
| Encoder | Shell out to `avifenc` (libavif). Settings: `--ignore-icc -q 50 -s 6 -j 1`. |
| Comments and notice pages | Converted too: `zzz-comments.avif`, `NNN.avif`. |
| GIF pages | First frame encoded to a still AVIF; animation is dropped. |
| Library originals | Each original moves to `~/Documents/Manga-originals/` once its AVIF copy is verified. The user deletes the backup. |
| Unreadable page bytes | Orchestrator decision, consistent with existing standing rule ("one dead image does not fail a chapter"): bytes that are not a readable image become a notice page, like a fetch miss. A chapter in which every image page is a fetch miss or a notice fails without `.ok` and is retried. The user may overrule. |
| Encoder rejects a readable image | Orchestrator decision, consistent with existing standing rule: the original bytes are kept unchanged (the page stays in its source format), reported as skipped and logged, never replaced by a notice. The user may overrule. |

## What this replaces

- **Pages kept in the source format.** `FetchChapterImages` keeps
  writing the fetched bytes, and a new conversion step in
  `executeTask` replaces each page file with its `.avif` before the
  `.ok` marker. No source-format page reaches a newly staged archive.
- **`layout.CommentsFilename = "zzz-comments.png"`.** It becomes
  `zzz-comments.avif`. Comments detection (`archive.Inspect`,
  `layout.IsImageEntry`) recognises both names through a new
  `layout.IsCommentsEntry`, because an unconverted archive (for
  example one restored from backup) still holds the PNG.
  **Follow-up:** once the library is converted and the backup
  deleted, the PNG name may be dropped. Keeping it costs one string
  compare, so it is not urgent.
- **Staging replaces by exact entry name.** It becomes replace by
  page stem (`chap-XXXX/<name-without-extension>`). A refreshed
  `zzz-comments.avif` must replace an old `zzz-comments.png`, not sit
  beside it as a second comments page.

## Part A: downloader change (repo code)

### A1. New feature package `internal/pageformat/`

It owns "a chapter folder's pages end up as AVIF". It imports nothing
from `pipeline`, `archive` or `downloader`.

- `Sniff(b []byte) Format`: identifies the real format by magic bytes
  (JPEG `FF D8 FF`, PNG `89 50 4E 47`, GIF `GIF8`, WebP
  `RIFF....WEBP`, AVIF `....ftypavif` / `ftypavis`). The file
  extension is never trusted: the source serves WebP under `.jpg`.
- `ConvertDir(ctx, dir string) ([]SkippedPage, error)`. Every regular
  file except `.ok`, `.done`, `*.part` and dotfiles is a page, whatever
  its extension; `Sniff` decides its format.
  - Pages are grouped by lower-cased stem first. Two pages with one
    stem (`001.jpg` and `001.png`, or `005.jpg` next to `005.avif`)
    would race for one output, so the call returns an error naming
    the stem before anything is touched.
  - AVIF already: left alone (renamed to `<stem>.avif` if needed). It
    takes no encoder slot, so re-checking a converted chapter never
    fails on a cancelled context.
  - JPEG or PNG: `avifenc` reads the file directly. If it refuses, Go
    decodes the file and `avifenc` gets a clean PNG instead.
  - WebP: decoded with `golang.org/x/image/webp` (already a
    dependency), written to a temporary PNG in the system temp dir,
    then encoded.
  - GIF: first frame drawn onto a canvas the size of the logical
    screen, written to a temporary PNG, then encoded.
  - Bytes that are not a readable image (HTML, truncated, empty,
    animated WebP, unknown format): the slot gets a notice page as
    `<stem>.avif` and the page is returned as a `SkippedPage`.
  - A page over `maxSide` (16384 px) on either side, read from its
    header: kept unchanged as `Kept`, taking no encoder slot, because
    libavif will not decode a side past 32768 px. Every `avifenc`
    output is also checked for an `ispe` box matching the source size;
    a mismatch counts as a rejection.
  - A readable image that `avifenc` still rejects after the Go
    decode: the original file is kept unchanged and returned as a
    `SkippedPage` with `Kept` set and a cause saying it could not be
    encoded.
  - Only a missing encoder, a cancelled context, a stem collision or
    a filesystem error is returned as an error.
  - Output is written to `<stem>.avif.part`, renamed to
    `<stem>.avif`, then the source is removed (unless the rename
    already replaced it). Temporary files are removed on every path.
  - Encoding is bounded by one process-wide set of encoder slots
    (`runtime.NumCPU()`), shared by every `ConvertDir` call, so
    concurrent chapters never start NumCPU encoders each. `avifenc`
    runs under `exec.CommandContext`, so cancelling stops it.
- `CheckEncoder() error` and `ErrEncoderMissing`: `avifenc` is
  resolved to an absolute path, from PATH and then the Homebrew
  locations, because launchd starts the MCP server with a minimal
  PATH. If it is missing, the error says to install it
  (`brew install libavif`).
- Settings live in one place, `encoderArgs`, with one comment
  explaining the quality choice.
- `internal/pageformat/AGENTS.md` records the invariants: extension
  is never trusted; every readable page leaves as AVIF unless the
  encoder rejects it, in which case the original bytes are kept;
  settings live in one place; one process-wide encode limit.

### A2. Wire it in

- `pipeline.executeTask`: after images and the comments render, it
  gives up its fetch slot, then calls `pageformat.ConvertDir`. So the
  next chapter downloads while this one encodes, which keeps
  `update-all` inside one Cloudflare token's lifetime. A conversion
  error fails the chapter (no `.ok`), the same as a fetch failure.
  Notice pages count as missing images in `Result.MissingImages`;
  pages kept in their original format are only logged. If fetch
  misses and notice pages together cover every image page (the
  comments page aside), the chapter fails without `.ok`, matching
  `FetchChapterImages`' "every image failed" rule.
- `pipeline.RunResult`: when there is at least one task, call
  `pageformat.CheckEncoder()` after `ListChapters` and before
  `runTasks`, so a missing `avifenc` fails fast once, before
  downloading any pages. This covers the CLI, `update-all` (which
  stops on it) and the MCP server, which maps it to the
  `ENCODER_MISSING` error code.
- `convertMarked`: before staging, every other `.ok` chapter in
  scratch (one an older binary finished but never staged) is
  converted too, so no source-format page reaches the archive.
  Chapters `runTasks` converted in this run are skipped.
- Comments are still rendered as PNG (`comments.Render` is
  unchanged) under `layout.LegacyCommentsFilename` in `chDir`, then
  converted to `zzz-comments.avif`. Missing-image placeholders work
  the same way.

### A3. Layout and archive

- `layout`: set `CommentsFilename = "zzz-comments.avif"` and add
  `LegacyCommentsFilename = "zzz-comments.png"`. Add
  `IsCommentsEntry(base string) bool` (true for both).
  `IsImageEntry` excludes both.
- `archive.Inspect`: use `IsCommentsEntry`.
- `archive.stageViaGoZip`: compute the scratch set keyed by
  `chapter/stem`, and skip existing entries whose `chapter/stem` is
  in it.
- `archive.stageViaOSZip`: before adding scratch files, list the
  existing archive with `zip.OpenReader` (reading is safe at zip64
  sizes; only Go's raw-copy writer is not). Run `zip -d` for entries
  whose stem matches a scratch entry but whose name differs. Same-name
  entries are still freshened by `zip`.

### A4. Docs

- `README.md`: requirements gain `avifenc`
  (`brew install libavif`); state that pages are stored as AVIF.
- `AGENTS.md`: add `internal/pageformat/AGENTS.md` to a folder index.
  The index is new, with the line "Read the folder's instructions
  file before editing there." Update the Comments section for the
  `.avif` name and stem-keyed replacement. Leave the stale
  "Post-download packaging" section alone and record it as a
  separate follow-up (see Follow-ups).
- No manga titles or source-site names anywhere (public repo).

### Tests (written first)

- `pageformat`:
  - Table test for `Sniff`, including WebP bytes under a `.jpg` name.
  - `ConvertDir` on a temp dir with a generated JPEG, PNG, an
    offset-frame GIF, a checked-in WebP fixture (`testdata/tiny.webp`),
    an existing AVIF, a JPEG under `.avif`, an odd extension and an
    upper-case extension.
    - Afterwards, every page is `<stem>.avif`, sniffs as AVIF, and no
      source file or `.part` remains; the GIF keeps its logical
      screen size.
    - An existing `.avif` keeps its bytes. `.ok` and dotfiles are
      untouched.
  - Truncated, HTML, empty and animated-WebP pages become notices
    and are returned as `SkippedPage`s.
  - A stand-in encoder that rejects everything leaves readable pages
    in place, byte for byte, reported with `Kept`; so does one that
    exits 0 but writes bytes that are not an AVIF.
  - A PNG (and a `zzz-comments.png`) one pixel taller than `maxSide`
    is kept byte for byte under its own name; one exactly `maxSide`
    tall converts. The `ispe` parser reads real `avifenc` output and
    rejects truncated or malformed bytes.
  - Two pages sharing a stem fail with an error naming it, and change
    nothing.
  - AVIF pages convert with a cancelled context; a page that needs
    encoding fails with `context.Canceled` and leaves no `.part`.
  - Idempotent second pass; missing directory fails.
  - Encoder lookup falls back to the Homebrew paths under an empty
    PATH and names `brew install libavif` when missing.
  - Tests that run `avifenc` call `t.Skip` when it is not installed.
- `layout`: `IsCommentsEntry` accepts both names. `IsImageEntry`
  rejects both and accepts `.avif`.
- `archive`:
  - `Inspect` reports comments for an archive holding
    `zzz-comments.avif`.
  - Staging a scratch chapter with `001.avif` and
    `zzz-comments.avif` into an archive holding `001.jpg` and
    `zzz-comments.png` leaves exactly one entry per stem. Tested on
    both paths: the OS-zip path via the existing
    `zip64SafeThreshold` override.
- `pipeline`:
  - `executeTask` with the fake fetcher ends with only `.avif` pages
    and `.ok`, and calls the fetch-done hook.
  - Some pages served as HTML become notices and the chapter
    succeeds; every page served as HTML fails the task with no `.ok`.
  - A leftover `.ok` scratch chapter holding a PNG is staged as AVIF.
  - `update-all` stops on a missing encoder.
- `mcp`: `ErrEncoderMissing` maps to `ENCODER_MISSING`.
- Existing pipeline or archive tests that asserted
  `zzz-comments.png` or source extensions are **behaviour-change test
  edits**, named in the report.

### Verification

`go test ./... && go vet ./... && gofmt -l .` is clean (with
`avifenc` installed, so no test skips).

Smoke test: `./bin/downloader sync-manga --to 1 --out <tmp> <url>`
against a throwaway output root. Then `unzip -l` shows only `.avif`
pages plus `zzz-comments.avif`. Do not run a full download as a test.

## Part B: library conversion (one-off, outside the repo)

A script in the session scratchpad, not committed. It is superseded
by Part A for new chapters and is deleted after the run.

For each `~/Documents/Manga/*.cbz`, in order of size, smallest first:

1. Skip `* (AVIF test).cbz` and any title already present in
   `~/Documents/Manga-originals/`, so a re-run resumes.
2. Take the same lock the downloader uses (`<root>/<name>.cbz.lock`,
   `flock(2)` via a small Python `fcntl` wrapper). If the lock is
   held, skip the title and report it.
3. Unzip into a scratch work dir. Encode each page with the same
   rules and flags as A1 (sniff the real format; WebP and GIF go via
   PNG). Copy entries that are not images unchanged.
4. **Verify before touching the library:**
   - The page count is equal: every source page stem has exactly one
     `.avif`.
   - Every `.avif` decodes (`avifdec` to a temporary file).
   - The new zip passes `unzip -tq`.
   - Any failure leaves the original in place and logs the title.
5. `zip -0`: pages are stored, matching the existing convention.
   Write to `<name>.cbz.avif-tmp` in the library dir; Komga ignores
   that extension.
6. Move the original to `~/Documents/Manga-originals/<name>.cbz`,
   then rename the temp file to `<name>.cbz`. Both moves are on the
   same volume.
7. Record a row: title, size before, size after, saving.

Run in the background with page encodes in parallel. Estimated time
is about 1–2 hours. Trial on the smallest title first and check it in
Komga before running the rest. Final output: a per-title table and
the total saving.

### Risks

| Risk | Mitigation |
|---|---|
| `update-all` runs while a title converts | Per-title lock (step 2). |
| `update-all` runs between B and A merging. Old code doesn't see `zzz-comments.avif`, so `sync-comments` would add a second comments page. | Tell the user not to run the downloader until Part A merges. A's stem-keyed staging would also clean such a duplicate on refresh. |
| Komga loses read progress when a file changes | Page count and order are unchanged. Komga re-analyses the changed file. Checked in the trial. |
| Panels on iPhone can't read AVIF | Originals are kept in the backup until the user confirms. |
| A colour page degrades | Not covered by the spike. Spot-check a colour title in the trial. |
| Disk | One title's work dir plus the backup (about 71 GB) at most. About 455 GB is free. |

## Follow-ups (not in this change)

- Drop `LegacyCommentsFilename` once no PNG-comments archives remain.
- `AGENTS.md` "Post-download packaging" still describes
  `package-cbz.sh` as the standard step, but the downloader writes
  `.cbz` directly. Remove or rewrite that section in its own change.
