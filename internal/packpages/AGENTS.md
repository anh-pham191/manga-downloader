# internal/packpages/

Owns `pack-pages`: chapter folders collected by hand (`chap-NNNN[-N]`,
page images plus an optional `comments.json`) packed into
`<root>/<name>.cbz`. It reuses `pageformat.ConvertDir`,
`comments.WritePage` and `archive.StageAndRename`; it fetches nothing.

## Invariants

- **Where comments go:** page N's comments are their own page,
  `layout.PageCommentsName(N)` (`00N_comments.avif`), which sorts right
  after `00N.avif`; the chapter's (page 0) are `zzz-comments.avif`.
  `layout.IsPageCommentsEntry` names are neither pages
  (`IsImageEntry`) nor the chapter's comments (`IsCommentsEntry`), so
  sync-comments still treats a chapter without `zzz-comments` as
  missing comments.

- **A chapter already in the archive is never replaced**, not even its
  comments page: it is listed as skipped and staged from nothing.
- **A chapter is packed whole or not at all.** A page that cannot be
  read, a page `ConvertDir` turns into a notice, or a `comments.json`
  that does not parse fails that chapter only; a page the encoder
  rejected (`SkippedPage.Kept`) is still a page.
- **Nothing packed, nothing written**: the archive is not opened for
  writing, and not created.
- Comment text goes through `comments.DropUndrawable`, so nothing the
  fonts or Twemoji lack is drawn as a box.
- **A file `comments.json` names as `media` is never a page**, even one
  named like a page. A missing or unreadable media file is a warning
  (`Opts.Warn`), never a failed chapter.

## Traps

- Media make the comments page taller; past `pageformat`'s `maxSide`
  (16384 px) it is kept as PNG rather than AVIF, so it costs more space.

- Takes the sync commands' lock (`<name>.cbz.lock`) but never their
  scratch folder: `StageAndRename` stages every `.ok` folder it finds,
  so sharing `.<name>.scratch` could stage a sync run's leftovers.
