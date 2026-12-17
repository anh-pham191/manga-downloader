# internal/site/madara/

Adapter for sites on the WordPress "Madara" manga theme. Owns the
chapter-list request, chapter-number parsing and chapter-page
selectors. Does not download Drive files or split PDFs: it returns a
`site.KindPDF` ref and `internal/gdrive` / `internal/pdfpages` do the rest.

## Invariants

- No site names, hosts or titles here: this is a platform adapter.
  Fixtures use `example.com` and "Sample Manga".
- The chapter list comes from `POST <manga-url>/ajax/chapters/` with an
  empty form and the manga URL as Referer. The real fetcher's `Post`
  already sends `X-Requested-With`; `fetcher` needs no change.
- Chapter numbers come from the last path segment of the chapter URL
  (query, fragment and trailing slash removed), in the dotted form
  `layout` expects: `tap-12-5` and `tap-12_5` are `"12.5"`, never
  `"12-5"`.
- No chapter is silently dropped. A slug with no number is numbered by
  position, counted from the oldest (the AJAX list is newest first):
  `"1".."N"` when no slug in the title has a number, `"0.K"` when some
  do, so it sorts before chapter 1 and never takes a later chapter's
  number. Each is logged (`numbered by position: <url> -> <n>`) through
  `Site.Logger`, which `siteresolve` sets from the run's logger.
  Positions stay stable only because sites append new chapters.
- One number, one chapter: duplicate URLs are dropped, and when two
  URLs share a number the first in list order (newest upload) wins and
  the other is logged. Two chapters must never map to one folder.
- A chapter page gives Drive PDF refs or page images, never both.
  Both, or no `div.reading-content` at all, is an error naming the
  chapter. Reading content with neither (a line of text, a non-Drive
  embed) is `site.ErrEmptyChapter`: the site has not filled the chapter
  in yet, and the pipeline skips it until it has.
- Drive iframes are checked first. Page images are the
  `img.wp-manga-chapter-img` tags when there are any; otherwise every
  `<img>` inside `div.reading-content` (the `div.page-box` layout), in
  document order. Either way the URL is the first non-empty of
  `data-src`, `data-lazy-src`, `src`, trimmed and made absolute;
  `data:` URIs and repeated URLs are skipped; Referer is the chapter URL.

## Traps

- A numberless chapter inserted among older ones (not appended) shifts
  the position numbers after it; already-downloaded folders then hold
  another chapter's pages under the old number.
- Ten or more numberless chapters in a numbered title give `0.10`,
  which sorts as `0.1` numerically and before `0.2` as a folder name.
- WordPress appends `-2` to a colliding slug, so a re-uploaded `tap-12`
  can become `tap-12-2` and read as chapter 12.2. This is a known
  limitation: the slug is all there is to go on.
- `src` on `img.wp-manga-chapter-img` is often a lazy-load placeholder
  and carries stray whitespace; `data-src` wins and values are trimmed.
- `Search` returns `errors.ErrUnsupported`; `discover` stays on the
  original source.
