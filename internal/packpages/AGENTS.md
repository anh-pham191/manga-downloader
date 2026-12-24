# internal/packpages/

Owns `pack-pages`: chapter folders collected by hand (`chap-NNNN[-N]`,
page images plus an optional `comments.json`) packed into
`<root>/<name>.cbz`. It reuses `pageformat.ConvertDir`,
`comments.WritePage` and `archive.StageAndRename`; it fetches nothing.

## Invariants

- **A chapter already in the archive is never replaced**, not even its
  comments page: it is listed as skipped and staged from nothing.
- **A chapter is packed whole or not at all.** A page that cannot be
  read, a page `ConvertDir` turns into a notice, or a `comments.json`
  that does not parse fails that chapter only; a page the encoder
  rejected (`SkippedPage.Kept`) is still a page.
- **Nothing packed, nothing written**: the archive is not opened for
  writing, and not created.
- Comment text goes through `comments.DropUndrawable`, so nothing the
  fonts lack is drawn as a box.

## Traps

- Takes the sync commands' lock (`<name>.cbz.lock`) but never their
  scratch folder: `StageAndRename` stages every `.ok` folder it finds,
  so sharing `.<name>.scratch` could stage a sync run's leftovers.
