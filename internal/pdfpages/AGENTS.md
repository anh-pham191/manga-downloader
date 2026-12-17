# internal/pdfpages/

Owns "a PDF becomes numbered page images". `Extract` writes
`layout.ImageName(firstIndex+i, ext)` per page; `CheckTools` lets a
caller fail fast with `ErrToolsMissing`. It does no AVIF conversion
(`pageformat.ConvertDir` does that afterwards) and no downloading.

## Invariants

- **Original bytes only where faithful.** A page is copied with
  `pdfimages -all` only when `copyable` says so: unrotated, no text,
  exactly one `-list` row, of type `image`, enc `jpeg` or `image`,
  colour `gray`/`rgb` (or `icc` with 1 or 3 components), drawn over
  the whole page (within 3%). Every other page is rendered with
  `pdftoppm -r 150 -png`. JP2 (`jpx`), JBIG2, CCITT and CMYK pages are
  rendered, because `pageformat.Sniff` cannot read what `pdfimages`
  writes for them.
- **One process per step in the common case.** `pdfinfo`, `pdfimages
  -list`, `pdftotext`, then one bulk `pdfimages -all -p`; `pdftoppm`
  runs once per run of consecutive rendered pages.
- **`destDir` only ever receives final `NNN.ext` pages,** and none on
  failure. All tool output goes to a private temp dir, so side files
  (`.params`, `.jb2g`, `.tif`, mask PNGs) are never counted as pages.
- **Tools are resolved to absolute paths** (PATH, then
  `/opt/homebrew/bin`, `/usr/local/bin`) and cached, because launchd
  starts the MCP server with a minimal PATH.
- Output files are matched by the page number in their names, never by
  position or digit width.

## Traps

- `pdfimages` ignores `/Decode` arrays and vector drawing over an
  image; neither shows in `-list`. A gray JPEG drawn with an inverted
  `/Decode`, or a page with path-only overlays, is copied as-is.
- `pdfinfo` reports the crop box, so a cropped page fails the
  full-page check and is rendered.
