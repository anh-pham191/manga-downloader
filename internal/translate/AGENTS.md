# internal/translate/

Owns "English chapter pages become lettered pages in another language, and
approved chapters go into the archive" (`Run`, `Pack`). It does not fetch
pages: the input is a folder of `chap-NNNN/` page folders.

## Invariants

- **The work folder is the contract between steps** (see `run.go` and the
  plan): `style.md` at the root; per chapter `src/`, `ocr.json`,
  `lines.json`, then `bubbles.json` and `vi.json` written together from the
  translator's blocks (`vi.json` last, so it marks the step done), `out/`,
  `fit.json`, `sheet.jpg`, `review.json`, then `READY` (with `NOTES` when the
  reviewer listed minor leftovers) or `HELD`, and `PACKED` after packing. A
  step is done when its output exists; every output is written as `.part`
  and renamed. A chapter translated before `lines.json` existed has
  `bubbles.json` and `vi.json` without it, and resumes from them.
- **Deleting a step's output means deleting every later output too.** A
  resumed chapter trusts what is on disk; `vi.json` and `review.json` that
  no longer match `bubbles.json` fail the chapter.
- **One review round.** `review.json` present means reviewed; fixes are
  lettered in and never reviewed again.
- **Pack never replaces a chapter** already in the archive.
- **Prompts name no series and no genre.** Genre and series voice live only in
  the local `style.md`.
- **Lettering values live only in `swift/render.swift`;** the language pair
  only in `lang.go`.
- **No test calls the real `claude`** (`testdata/fakeclaude.sh`).

## Traps

- Vision splits hyphenated words across lines; `Group` rejoins them.
- `Group` is only a hint; the translator's blocks decide what is erased and
  lettered together.
- `render` writes its destination atomically and picks the format from the
  extension, so pass real page names (into `out.part/`), not `.part` files.
  It writes only JPEG and PNG: a lettered `.webp` or `.gif` page is
  `<stem>.png` in `out/` (`outNames`), so list `out/` by those names.
- The Swift helpers are cached by source hash under the user cache dir; an
  edited `.swift` file recompiles on the next run.
- A reviewer's fix to a skipped bubble must clear `Skip`, or it is never
  lettered.
- `claude -p` loads the user's CLAUDE.md, settings and hooks unless run with
  `--setting-sources ""` from a neutral folder.
