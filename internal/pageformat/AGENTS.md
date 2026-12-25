# internal/pageformat/

Owns "a chapter folder's pages end up as AVIF". `ConvertDir` replaces
every page with `<stem>.avif`; `CheckEncoder` lets a caller fail fast
when `avifenc` is missing. `DecodeStill` decodes a still from bytes
with the same decoders (packpages uses it for comment images). It imports nothing from `pipeline`,
`archive` or `downloader`.

## Invariants

- **The extension is never trusted.** Every regular file except `.ok`,
  `.done`, `*.part` and dotfiles is a page, and `Sniff` decides its
  format from its bytes. The source serves WebP under `.jpg`, and a
  URL can give a page any extension.
- **Every readable page leaves as AVIF unless the encoder rejects it
  or it is over `maxSide`; then the original bytes are kept**
  (`SkippedPage.Kept`).
  Only bytes that are not a readable image become a notice page. Both
  are returned in `[]SkippedPage`. One bad image never fails a
  chapter; only a missing encoder, a cancelled context, two pages
  sharing a stem (`ErrStemClash`, so callers can tell it from a
  filesystem error) or a filesystem error does.
- **Settings live in one place:** `encoderArgs` in `encoder.go`.
- **One process-wide encode limit.** `encodeSlots` (NumCPU) is shared
  by every `ConvertDir` call, so concurrent chapters never start
  NumCPU encoders each.
- `ConvertDir` is idempotent: AVIF pages take no encoder slot.

## Traps

- `avifenc` exits 0 for a page past 32768 px on a side, but libavif
  will not decode the file. `maxSide` (16384) keeps such pages, long
  comments pages included, in their original format. Every output is
  also checked for an `ispe` matching the source size, as a backstop.
- `avifenc` is resolved to an absolute path, because a process
  started by launchd gets a minimal PATH.
- When a source is already named `<stem>.avif` (or differs only in
  case on a case-insensitive volume), the rename replaces it; deleting
  the "source" afterwards would delete the new page.
- Two pages with one stem (`001.jpg` and `001.png`, or `005.jpg` next
  to `005.avif`) would race for one output, so `ConvertDir` refuses
  the folder before converting anything.
- GIF first frames can be smaller than the logical screen; they are
  drawn onto a full-size canvas. Animated WebP cannot be decoded and
  becomes a notice.
- Temporary PNGs go to the system temp dir, never the chapter folder.
