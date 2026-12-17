# internal/site/madara/

Adapter for WordPress "Madara" theme sites: the chapter-list request,
chapter numbers and chapter-page selectors. Drive PDFs come back as
`site.KindPDF` refs; `internal/gdrive` and `internal/pdfpages` do the rest.

## Invariants

- No site names, hosts or titles: fixtures use `example.com` and
  "Sample Manga".
- The list is `POST <manga-url>/ajax/chapters/`, empty form, manga URL
  as Referer.
- A chapter number is the last path segment of its URL, dotted:
  `tap-12-5` and `tap-12_5` are `"12.5"`.
- No chapter is silently dropped. A numberless slug is numbered by
  position from the oldest: `"1".."N"` if no slug has a number, else
  `"0.K"`, skipping any `"0.K"` a slug holds. Each is logged through
  `Site.Logger`. When two URLs share a number the newest wins and the
  other is logged: two chapters never share a folder.
- A page gives Drive refs or images, never both; both, or no
  `div.reading-content`, is an error naming the chapter.
  `site.ErrEmptyChapter` only when the reading content has no `<img>`
  and no `<iframe>`; tags that give no page are a "selectors may need
  updating" error, never an empty chapter.
- An iframe is a Drive PDF when any of `data-lazy-src`, `data-src`,
  `src` is on a host `gdrive.IsHost` accepts. Images are the
  `img.wp-manga-chapter-img` tags, else every `<img>` in reading
  content; the URL is the first usable of `data-src`, `data-lazy-src`,
  `data-original`, `data-srcset`, `src`, `srcset` (first candidate),
  trimmed and absolute, skipping `data:`, `about:blank` and repeats.

## Traps

- Position numbers hold only while sites append: a numberless chapter
  inserted among older ones shifts the numbers after it.
- Ten or more numberless chapters give `0.10`, which sorts as `0.1`.
- WordPress turns a re-uploaded `tap-12` into `tap-12-2` (chapter 12.2).
- `Search` returns `errors.ErrUnsupported`.
