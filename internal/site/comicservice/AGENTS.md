# internal/site/comicservice/

Adapter for sites on the "ComicService.asmx" comic platform: the
chapter-list service, chapter numbers and chapter-page selectors.
Its kind is `comicservice`.

## Invariants

- No site names, hosts or titles: fixtures use `example.com`,
  `img.example.net` and "Sample Manga".
- The list is `GET https://<host>/Comic/Services/ComicService.asmx/ChapterList?slug=<slug>`
  with the fetcher's default headers. It returns `{"data":[...]}`,
  newest first, with `chapter_num`, `chapter_name` and `image_num`.
  The title page links only the newest ~20 chapters.
- A chapter URL is `https://<host>/truyen-tranh/<slug>/chuong-<chapter_num>`,
  `chapter_num` as the site wrote it; the chapter number is its
  canonical float form (`12.50` is `"12.5"`).
- No chapter is silently dropped. A text `chapter_num` is numbered by
  `site.NumberByPosition`; a null or empty one has no URL and is
  skipped. Shared numbers: the newest wins. Each is logged.
- Pages are the `<img>` in `div.reading-detail` whose NFC alt holds
  "ảnh số" (not the banner); URL from `data-src`, `data-sv1`, `src`,
  skipping `data:`. None is `site.ErrEmptyChapter`; no reading area, or
  page tags with no URL, is a "selectors may need updating" error.
- Images are on a separate CDN host that returns 403 without Referer
  `https://<page host>/`.

## Traps

- Every page, the title page included, needs the host's `cf_clearance`
  and the browser User-Agent, or it returns 403.
- Detection: `gOpts.comicId` is on title and chapter pages;
  `ComicService.asmx` is not in any page's HTML.
- A count that differs from `image_num` is only a warning.
- `Search` returns `errors.ErrUnsupported`.
