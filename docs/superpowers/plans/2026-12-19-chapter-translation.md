# Chapter Translation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn folders of English chapter pages into lettered Vietnamese pages. One command does the slow work without a Claude Code session watching it. A second command packs the approved chapters into an existing archive.

**Architecture:** A new feature folder, `internal/translate/`, holds four pieces:
- **Two macOS helpers in Swift**, embedded in the binary and compiled on first use:
  - `ocr` uses Apple Vision to find the text and its boxes;
  - `render` erases each bubble and letters the new text, and also draws contact sheets.
- **Go code** groups the recognised lines into bubbles and runs each chapter's steps with resume. It also packs approved chapters through the existing `pageformat` and `archive` code.
- **A `Translator` interface.** Its one implementation runs `claude -p` with a fresh context per chapter: once to translate and once to review, each with a JSON schema.
- **A per-series `style.md`**, which keeps the voice and the name spellings the same across chapters.

A private skill under `~/.claude/skills/`, which is not in the repo, covers:
- fetching the English pages;
- writing `style.md`;
- running the two commands;
- reading the contact sheets.

**Tech Stack:** Go (`os/exec`, `embed`, `encoding/json`); Swift with AppKit and Vision, built by `swiftc` (Xcode command-line tools); the Claude Code CLI (`claude -p`, tested with 2.1.353); the existing `internal/pageformat` (`avifenc`) and `internal/archive`.

**Spec:** this file. Decisions agreed with the owner on 2026-12-19:
1. **Engine:** headless `claude -p` on the owner's subscription, with no API key.
2. **Location:** the tooling lives in this repo, kept generic. The English-page fetcher and the per-series style files stay local and gitignored.
3. **Review before packing:** an agent reviews each chapter, with **one** round. The reviewer corrects bad bubbles, the pages are lettered again, and a chapter is held only if the reviewer still flags it. The owner then skims a contact sheet per chapter before packing.
4. **Input:** a folder of pages per chapter (`<pages>/chap-NNNN/*.jpg|png|webp`), so the repo never names the site the English pages come from.
5. **Scope:** any series; the language pair is English → Vietnamese for now. The recognition language and the target language are constants in one place (`lang.go`), not spread through the code.

The trial that proved the approach was one 6-page chapter with 61 bubbles (named in `SOURCES.local.md`). Its tuned values are pinned below.

## Global Constraints

- **Public repo:** no real hostnames or manga titles in code, tests, fixtures, docs, prompts, this plan or commit messages. Use `example.com` and "Sample Manga". Real names live only in `SOURCES.local.md`, the private skill, and the work folders under `downloads/`, which is gitignored.
- **Work folder:** `downloads/translate/<name>/`, inside the repo's gitignored `downloads/`, or set with `--work`. It holds `style.md` and one `chap-NNNN/` per chapter.
- **macOS only.** `translate` checks for `swiftc` on start and fails at once with `translate needs swiftc (xcode-select --install)` if it is missing. Every other command is unaffected.
- **Pinned lettering values** (from the trial):
  - **Font:** `ChalkboardSE-Bold` for text in capitals, `ChalkboardSE-Regular` for any text with a lowercase letter (handwritten notes).
  - **Erase area:** the bubble box plus 5 px of padding, filled as a rounded rectangle with a radius of 6.
  - **Fill colour:** the median grey of a 3-px ring just outside the box. A median above 0.6 is filled pure white.
  - **Text colour:** black, or white when the fill is below 0.5 (text on a dark panel).
  - **Accent room:** the text area is the padded box grown by 2 px each side and by 6% of its height top and bottom.
  - **Size:** start at `min(lineHeight*1.05, 26)` pt, step down 0.5 pt until the text fits the height and the widest word fits the width. Stop at 7 pt; a bubble at 7 pt that still doesn't fit is reported `fit: false`.
  - **Text layout:** line-height multiple 0.92, centred, words wrapped whole; the area actually drawn is filled again behind the text.
- **Pinned grouping values:** lines join a bubble when the vertical gap is between `-0.5×h` and `1.2×h` (h = the taller of the two lines) and the centres differ by less than `0.6 × max(width)`; groups whose boxes overlap then merge. Lines are taken in reading order by `(y, x)`. (Retuned after the first real chapters; `bubbles.go` is the source of truth.)
- **OCR:** Vision `.accurate`, language `en-US`, language correction on.
- **Claude calls:**
  - **Fresh context:** every call runs `claude -p` with `--no-session-persistence --output-format json --json-schema <schema>`.
  - **Tools:** only the `Read` tool, allowed only on that chapter's work folder (`--add-dir`); no MCP servers (`--strict-mcp-config`).
  - **Model:** `--model` from the command's flag, omitted when the flag is empty.
  - **Spike:** Task 3 checks the exact flag spellings against the installed CLI before relying on them.
- **Pack never replaces a chapter** already in the archive. It lists such chapters and skips them.
- **Gates,** once per change, after each task's last edit: `go build ./... && go test -count=1 ./... && go vet ./... && gofmt -l .`, all clean. Tests that need `swiftc` skip when it is missing. No test calls the real `claude`.
- **Budgets:** source files ~800 lines; folders ~15–25 files; folder `AGENTS.md` ~20–40 lines.
- **Never** overwrite `bin/downloader` in place. Build beside it and `mv`.
- **Commits:** only after the owner approves this plan; on a branch `feat/translate`, one commit per task, NZ English, comments that describe the present.

## What this replaces

- **Trial scripts:** the scratch scripts from the trial (`ocr.swift`, `render.swift`, `group.py` in the session scratchpad) are superseded. They are deleted when Task 7 passes, and nothing in the repo refers to them.
- **Existing behaviour:** nothing in the repo is replaced. The trial's chapter 33 already in the owner's archive stays as it is, because pack never replaces a chapter.

## Review Focus

1. **A page with no text**, such as a splash page or a scanlator credit page: it is copied unchanged and counts as done, not a failure. → Task 4, `TestRun_PageWithoutTextIsCopied`.
2. **`claude` fails** (not logged in, usage limit, bad JSON, or a missing or unknown bubble id): that chapter fails with the reason in `error.txt`, other chapters carry on, the run exits 1, and a rerun retries only that step. → Task 3, `TestClaude_RejectsMissingIDs`, `TestClaude_ErrorCarriesStderr`; Task 4, `TestRun_TranslatorErrorFailsOnlyThatChapter`.
3. **An interrupted run:** a rerun skips every step whose output file exists, and every output is written atomically, so a half-written file is never mistaken for a finished step. → Task 4, `TestRun_ResumesAfterTranslate`.
4. **Text on a dark panel:** it is lettered in white on the panel's own grey, not black on black. → Task 1, `TestRender_DarkPanelUsesWhiteText`.
5. **A chapter already in the archive** (the trial's 33): pack lists it, skips it and leaves the archive's bytes for that chapter unchanged. → Task 5, `TestPack_SkipsChapterAlreadyInArchive`.

---

## File Structure

| File | Responsibility |
|---|---|
| `internal/translate/AGENTS.md` | Folder rules: invariants and traps below |
| `internal/translate/lang.go` | `SourceLang = "en-US"`, `TargetLang = "Vietnamese"` |
| `internal/translate/swift/ocr.swift` | Vision OCR → JSON lines with pixel boxes |
| `internal/translate/swift/render.swift` | Two modes: `letter` (erase + letter, prints fit report) and `sheet` (contact sheet) |
| `internal/translate/tools.go` | Embed the Swift sources, compile to the user cache by content hash, run them |
| `internal/translate/bubbles.go` | Group OCR lines into bubbles |
| `internal/translate/claude.go` | `Translator` interface and the `claude -p` implementation |
| `internal/translate/prompts.go` + `prompts/translate.md`, `prompts/review.md` | Prompt text (embedded) and JSON schemas |
| `internal/translate/run.go` | Per-chapter steps, resume, concurrency, status |
| `internal/translate/pack.go` | Ready chapters → AVIF → archive |
| `cmd_translate.go` | `translate` and `translate-pack` commands |
| `README.md`, `AGENTS.md` | Command docs; folder index line |

### Per-chapter work folder (the contract between steps)

```
downloads/translate/<name>/
  style.md                 series voice + glossary (required; written by the skill)
  chap-0034/
    src/001.jpg …          copied from the input folder on first run
    ocr.json               []PageLines
    bubbles.json           []Bubble
    vi.json                []Text in bubble order
    out/001.jpg …          lettered pages (same names as src)
    fit.json               []Fit from the last render
    review.json            ReviewResult (written once; its presence = reviewed)
    sheet.jpg              contact sheet of out/
    READY | HELD           one marker; HELD's body lists the reasons
    error.txt              last failure, removed on success
```

A step is done when its output exists. `out/`, `fit.json` and `sheet.jpg` are produced together by one render step and are written last via a `.rendered` marker. Every file is written to `name.part` and renamed.

---

### Task 1: Swift helpers and their Go runner

**Files:**
- Create: `internal/translate/swift/ocr.swift`, `internal/translate/swift/render.swift`, `internal/translate/tools.go`, `internal/translate/lang.go`
- Test: `internal/translate/tools_test.go`

**Interfaces:**
- Produces:
  ```go
  type Line struct{ X, Y, W, H float64; Text string }          // pixels, origin top-left
  type PageLines struct{ Page string; Width, Height int; Lines []Line }
  type LetterBubble struct{ ID string; Box [4]float64; LineHeight float64; Text string }
  type Fit struct{ ID string; Size float64; Fit bool }
  type Tools struct{ ocr, render string }                       // compiled binary paths
  func EnsureTools(ctx context.Context) (Tools, error)          // compiles into os.UserCacheDir()/downloader/translate/<sha256[:12]>/
  func (t Tools) OCR(ctx context.Context, lang string, pages []string) ([]PageLines, error)
  func (t Tools) Letter(ctx context.Context, src, dst string, bubbles []LetterBubble) ([]Fit, error)
  func (t Tools) Sheet(ctx context.Context, pages []string, dst string) error
  ```
- `ocr` CLI: `ocr <lang> <image>...` → JSON `[]PageLines` on stdout.
- `render` CLI: `render letter <src> <dst> <bubbles.json>` → JSON `[]Fit` on stdout; `render sheet <dst> <page>...` → a JPEG grid, 4 per row, each page 360 px wide, file name under each.
- **Port from the trial scripts** (the trial's local scratch scripts, since deleted), applying the pinned values in Global Constraints, which differ from the trial in: JSON out instead of TSV, white text on dark fill, fit report, sheet mode, and JPEG quality 0.92.

- [ ] **Step 1: Write the failing tests.** Each test skips when `exec.LookPath("swiftc")` fails. Fixtures are drawn in the test with Go's `image` package plus one Vision-readable caption made by `render letter` itself:
  - `TestEnsureTools_CompilesOnceAndCaches`: two calls return the same paths, and the second doesn't run `swiftc` (check the binary's mtime is unchanged).
  - `TestRender_LettersAndOCRReadsItBack`: a 800×400 white PNG, bubble `{ID:"a", Box:{100,100,300,120}, LineHeight:20, Text:"XIN CHÀO CÁC BẠN"}` → `Letter` reports `Fit:true`; `OCR("vi-VT", dst)` finds a line containing `CHÀO`.
  - `TestRender_DarkPanelUsesWhiteText`: a page filled grey 0.2, the same bubble; in the output, the brightest pixel inside the box is > 0.9 and the median is < 0.5.
  - `TestRender_OverlongTextReportsNoFit`: box 40×20 with 300 characters of text → `Fit:false`, `Size == 7`.
  - `TestOCR_ReturnsPixelBoxesTopLeft`: after lettering text into the top third of a page, the OCR line's `Y` is < height/3.
  - `TestSheet_WritesJPEG`: three pages → `dst` exists and starts with `FF D8`.
- [ ] **Step 2:** `go test ./internal/translate/ -run 'Ensure|Render|OCR|Sheet' -v` → FAIL (undefined).
- [ ] **Step 3: Implement** the files above. `EnsureTools` writes the embedded sources to a temp folder inside the cache, then runs `swiftc -O -o <bin>.part` and renames the result into place. `swiftc`'s stderr goes into the returned error. Helper failures return `fmt.Errorf("render %s: %w: %s", page, err, stderr)`.
- [ ] **Step 4:** the same command → PASS.
- [ ] **Step 5:** run the gates, then commit: `translate: add Vision OCR and lettering helpers`.

### Task 2: Grouping lines into bubbles

**Files:**
- Create: `internal/translate/bubbles.go`
- Test: `internal/translate/bubbles_test.go`

**Interfaces:**
- Consumes: `PageLines`, `Line` (Task 1).
- Produces:
  ```go
  type Bubble struct{ ID, Page string; Box [4]float64; LineHeight float64; EN string }
  func Group(pages []PageLines) []Bubble   // ID = "<page stem>-<NN>", NN from 01 in reading order per page
  ```

- [ ] **Step 1: Write the failing tests:**
  - `TestGroup_StackedLinesFormOneBubble`: three lines at x=100, w=80, h=20, y=100/122/144 → one bubble, `EN == "A B C"` (texts joined with a space), box `{100,100,80,64}`, `LineHeight == 20`.
  - `TestGroup_SideBySideBubblesStaySeparate`: two stacks at x=100 and x=400, same y values → two bubbles, IDs `002-01` (x=100) and `002-02`.
  - `TestGroup_LargeGapSplits`: a gap of 1.0×h → two bubbles.
  - `TestGroup_HyphenatedLineJoinsWithoutSpace`: lines `"SAM-"`, `"PLE"` → `EN == "SAMPLE"`. A trailing `-` after a letter joins without a space. The trial's OCR split a name the same way, which needed fixing by hand.
  - `TestGroup_EmptyPageGivesNoBubbles`.
- [ ] **Step 2:** `go test ./internal/translate/ -run Group -v` → FAIL.
- [ ] **Step 3: Implement `Group`** with the pinned grouping rule: each line joins the most recent group whose last line satisfies the gap and centre tests.
- [ ] **Step 4:** → PASS.
- [ ] **Step 5:** gates, then commit: `translate: group recognised lines into bubbles`.

### Task 3: The translator: `claude -p` with schemas

**Files:**
- Create: `internal/translate/claude.go`, `internal/translate/prompts.go`, `internal/translate/prompts/translate.md`, `internal/translate/prompts/review.md`
- Test: `internal/translate/claude_test.go`, `internal/translate/testdata/fakeclaude.sh`

**Interfaces:**
- Consumes: `Bubble` (Task 2), `Fit` (Task 1).
- Produces:
  ```go
  type Text struct{ ID, VI string; Skip bool }   // Skip: leave the original (sound effects drawn as art)
  type Fix struct{ ID, VI, Reason string }
  type ReviewResult struct{ Fixes []Fix; Hold bool; Reasons []string }
  type TranslateRequest struct{ Dir, Style string; Bubbles []Bubble }          // Dir = chapter work folder; pages in Dir/src
  type ReviewRequest struct{ Dir, Style string; Bubbles []Bubble; Texts []Text; Fits []Fit } // lettered pages in Dir/out
  type Translator interface {
      Translate(ctx context.Context, r TranslateRequest) ([]Text, error)
      Review(ctx context.Context, r ReviewRequest) (ReviewResult, error)
  }
  type Claude struct{ Bin, Model string }   // Bin defaults to "claude"
  ```
- **Prompts** say what to do, not which series. Placeholders filled with `text/template`: `{{.Style}}`, `{{.Target}}`, `{{.BubblesJSON}}`, and for review `{{.TextsJSON}}` and `{{.FitsJSON}}`.
  - **`translate.md`:**
    - translate every bubble into the target language, following the style file;
    - read the pages in `src/` (with the Read tool) to see who is speaking, and choose forms of address from that;
    - keep jokes and wordplay working, not literal;
    - `Skip` only for sound effects drawn as art;
    - return every id exactly once;
    - keep handwritten side notes in sentence case and everything else in capitals, as in the source.
  - **`review.md`:**
    - compare the English pages (`src/`) and the lettered pages (`out/`);
    - return a `Fix` for a wrong meaning, a wrong name spelling against the style glossary, the wrong form of address, or a bubble with `fit:false` (give shorter text);
    - set `Hold` with reasons only for what a text fix can't solve, such as English left visible or text over artwork.
- **Schemas** (JSON Schema, from `prompts.go`):
  - translate: `{"texts":[{"id","vi","skip"}]}`;
  - review: `{"fixes":[{"id","vi","reason"}],"hold":bool,"reasons":[string]}`.

- [ ] **Step 1: Spike** (orchestrator only, one real call, about 1 minute). Run `claude -p --output-format json --json-schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' --no-session-persistence --strict-mcp-config --tools Read --add-dir /tmp 'Reply ok=true'`.
  - Record where the structured result sits in the JSON output (expected: `.structured_output`; otherwise `.result` holds JSON text).
  - Record how `is_error` is reported.
  - Write both into this task's brief before Step 3. If a flag is spelled differently, correct this plan's Global Constraints.
- [ ] **Step 2: Write the failing tests.** `testdata/fakeclaude.sh` records its argv and stdin to `$FAKE_LOG`, then prints `$FAKE_OUT` and exits `$FAKE_CODE`.
  - `TestClaude_ArgsAndPrompt`: `Translate` runs with `-p`, `--output-format json`, `--json-schema`, `--no-session-persistence`, `--strict-mcp-config`, `--tools Read`, `--add-dir <Dir>`, and `--model m` only when Model is set. The prompt contains the style text and every bubble id.
  - `TestClaude_ParsesTexts`: a canned output with 2 texts → 2 `Text`s.
  - `TestClaude_RejectsMissingIDs`: the output is missing one id → error naming it.
  - `TestClaude_RejectsUnknownIDs`.
  - `TestClaude_ErrorCarriesStderr`: exit 1 with stderr `usage limit` → error contains `usage limit`.
  - `TestClaude_IsErrorTrueIsAnError`.
  - `TestClaude_ReviewParses`: one fix, hold false.
  - `TestClaude_ReviewRejectsUnknownFixID`.
- [ ] **Step 3: Implement.** The prompt goes on stdin, not argv, because a chapter's bubbles can exceed argv limits. Context timeout: 10 minutes per call.
- [ ] **Step 4:** `go test ./internal/translate/ -run Claude -v` → PASS.
- [ ] **Step 5:** gates, then commit: `translate: run translation and review through claude -p`.

### Task 4: Per-chapter steps with resume

**Files:**
- Create: `internal/translate/run.go`
- Test: `internal/translate/run_test.go`

**Interfaces:**
- Consumes: `Tools` (Task 1; used through the interface below so tests can fake it), `Group` (Task 2), `Translator` (Task 3).
- Produces:
  ```go
  type Helpers interface {
      OCR(ctx context.Context, lang string, pages []string) ([]PageLines, error)
      Letter(ctx context.Context, src, dst string, bubbles []LetterBubble) ([]Fit, error)
      Sheet(ctx context.Context, pages []string, dst string) error
  }
  type Opts struct {
      Pages, Work string     // input root (chap-NNNN/ folders) and work root (holds style.md)
      From, To    float64    // inclusive chapter range; 0 = open
      Concurrency int        // default 2
      Helpers     Helpers
      Translator  Translator
      Log         io.Writer
  }
  type ChapterStatus struct{ Folder, State string; Reasons []string; Err error } // State: "ready", "held", "failed"
  func Run(ctx context.Context, o Opts) ([]ChapterStatus, error) // error only for setup faults (no style.md, no chapters)
  ```
- **Steps per chapter, in order**, each skipped when its output exists:
  1. copy the pages into `src/`;
  2. OCR → `ocr.json`;
  3. group → `bubbles.json`;
  4. translate → `vi.json`;
  5. letter all pages → `out/` and `fit.json`, plus `sheet.jpg`, then `.rendered`;
  6. review → `review.json`;
  7. if the review has fixes: apply them to `vi.json`, remove `.rendered`, and letter again with the same step 5. There is never a second review.
  8. write `READY`, or `HELD` when the review says hold, or when any bubble is still `fit:false` after the re-render.

  Pages with no bubbles are copied to `out/` unchanged. A skipped `Text` is left out of the lettering. A chapter that is already `READY` or `HELD` is skipped completely.

- [ ] **Step 1: Write the failing tests**, with a fake `Helpers` (it copies src to dst and returns canned lines and fits) and a fake `Translator` (it counts calls):
  - `TestRun_FullChapterBecomesReady`: one chapter with 2 pages → `READY`; `out/` has 2 files; translate and review each called once.
  - `TestRun_ResumesAfterTranslate`: `vi.json` already present → translate is not called.
  - `TestRun_PartFileIsNotAFinishedStep`: a leftover `vi.json.part` → translate is called.
  - `TestRun_ReviewFixIsAppliedAndRelettered`: the review returns a fix for `002-01` → `vi.json` has the new text, Letter runs twice for that page, Review runs once.
  - `TestRun_HoldWritesReasons`: hold → `HELD` contains the reasons; state `held`.
  - `TestRun_StillOverflowingAfterFixIsHeld`: the second render reports `fit:false` → `held`, with a reason naming the bubble id.
  - `TestRun_PageWithoutTextIsCopied`: a page with no OCR lines → copied byte for byte into `out/`; chapter `READY`.
  - `TestRun_TranslatorErrorFailsOnlyThatChapter`: 2 chapters, translate fails on one → that one is `failed` with `error.txt`, the other is `READY`.
  - `TestRun_MissingStyleIsSetupError`: no `style.md` → error, and nothing is created.
  - `TestRun_RangeFilters`: chapters 33–36 with `From:34, To:35` → only those two are processed.
  - `TestRun_DoneChapterIsSkipped`: `READY` already present → no helper calls.
- [ ] **Step 2:** `go test ./internal/translate/ -run Run -v` → FAIL.
- [ ] **Step 3: Implement.** Chapter folders are matched by `^chap-\d+(-\d+)?$`; the number comes from the name (`chap-0227-5` → 227.5). Work runs in a pool of `Concurrency` goroutines; each chapter's status is logged one line at a time.
- [ ] **Step 4:** → PASS.
- [ ] **Step 5:** gates, then commit: `translate: run each chapter's steps with resume and one review round`.

### Task 5: Packing ready chapters

**Files:**
- Create: `internal/translate/pack.go`
- Test: `internal/translate/pack_test.go`

**Interfaces:**
- Consumes: `pageformat.ConvertDir`, `archive.Inspect`, `archive.StageAndRename`.
- Produces:
  ```go
  type PackResult struct{ Packed, Skipped, NotReady []string } // folder names; Skipped = already in archive
  func Pack(ctx context.Context, work, cbz string, from, to float64) (PackResult, error)
  ```
- **What it does:**
  - copy each `READY` chapter's `out/` into a fresh scratch folder (the system temp dir) as `chap-NNNN/NNN.<ext>`, renumbered from 001 in name order;
  - write `.ok`, run `ConvertDir`, then `StageAndRename` (the scratch folder holds only these chapters);
  - remove the scratch folder afterwards;
  - write `PACKED` in the chapter's work folder, so a second pack reports it as packed, not ready.
- [ ] **Step 1: Write the failing tests** (they skip when `avifenc` is missing, like the existing pageformat tests):
  - `TestPack_AddsReadyChapters`: two ready chapters → the archive has `chap-0034/001.avif` and so on, and `PackResult.Packed` lists both.
  - `TestPack_SkipsChapterAlreadyInArchive`: the archive already has `chap-0033` → `Skipped` contains it, and that chapter's entries are byte-identical afterwards.
  - `TestPack_HeldAndUnfinishedAreNotReady`.
  - `TestPack_CreatesArchiveWhenMissing`.
  - `TestPack_SecondPackPacksNothing`.
- [ ] **Step 2:** → FAIL. **Step 3:** implement. **Step 4:** → PASS.
- [ ] **Step 5:** gates, then commit: `translate: pack ready chapters into the archive`.

### Task 6: Commands and docs

**Files:**
- Create: `cmd_translate.go`, `cmd_translate_test.go`, `internal/translate/AGENTS.md`
- Modify: `main.go` (two `case` lines and the usage text), `README.md` (a "Translating chapters" section), `AGENTS.md` (the folder-index line, and one sentence in "What this is")

**Interfaces:**
- **`downloader translate --name "<Title>" --pages <dir> [--work <dir>] [--from N] [--to N] [--concurrency 2] [--model M]`**
  - The work root defaults to `downloads/translate/<name>`.
  - Prints one line per chapter, then a summary `ready N, held N, failed N` and the path of each held or failed chapter's folder.
  - Exits 1 if any chapter failed.
- **`downloader translate-pack --name "<Title>" [--out <root>] [--work <dir>] [--from N] [--to N]`**
  - The archive is `<out>/<name>.cbz`, with the same `--out` default as `sync-manga`.
  - Prints the packed, skipped and not-ready lists.
- **Folder `AGENTS.md`** (~25 lines):
  - **What it owns:** English chapter pages to lettered pages, and packing them. It does not fetch pages.
  - **Invariants:**
    - the work-folder contract;
    - one review round;
    - pack never replaces a chapter;
    - prompts name no series;
    - lettering values live only in `render.swift`;
    - languages only in `lang.go`.
  - **Traps:**
    - Vision splits hyphenated words;
    - `claude -p` loads user settings unless told not to;
    - the Swift cache is keyed by source hash, so an edited helper recompiles.

- [ ] **Step 1: Write the failing tests:**
  - `TestRunTranslate_RequiresNameAndPages`: exit 2 with usage.
  - `TestRunTranslate_MissingStyleSaysWhere`: stderr names `<work>/style.md`.
  - `TestRunTranslatePack_ReportsSkipped`: uses a fake work folder with one `READY` chapter that is already in the archive.
- [ ] **Step 2:** → FAIL. **Step 3:** implement, with the flag parsing following `sync-manga`'s style. **Step 4:** → PASS.
- [ ] **Step 5:** gates; a grep of the tracked files for the trial's real title, character names and page source (listed in `SOURCES.local.md`) prints nothing; commit: `translate: add translate and translate-pack commands`.

### Task 7: Private skill, fetcher and the end-to-end check (orchestrator, not committed)

**Files** (outside the repo):
- `~/.claude/skills/translate-manga/SKILL.md`
- `~/.claude/skills/translate-manga/fetch-en.sh`
- `downloads/translate/<Title>/style.md` for the trial series

**What each file does:**
- **The skill** gives the steps:
  1. find the English source (pointer: `SOURCES.local.md`);
  2. fetch pages with `fetch-en.sh`;
  3. write `style.md` by recognising the existing Vietnamese chapters' text and taking forms of address, swearing level and name spellings from it. This needs a subagent, not the main session.
  4. run `translate` in batches of about 20 chapters;
  5. view each `sheet.jpg` (or have a subagent summarise them) and show the owner;
  6. run `translate-pack` after the owner's go-ahead;
  7. clean up the work folders once packed.
- **The fetcher:** `fetch-en.sh <manga-id> <from> <to> <dest>` uses the public chapter-feed and page-server API, as in the trial. It writes `<dest>/chap-NNNN/NNN.jpg`, skips chapters already fetched, sleeps 1 s between pages, and drops a chapter's first page when it is a scanlator credit banner, judged by width under 600 px.
  - It takes the first English group for each chapter number and logs any chapter that has duplicates.
- **`style.md`:** the trial's findings on forms of address, swearing level and name spellings (kept only in the local file).

**Steps:**
- [ ] **Step 1:** write the three files.
- [ ] **Step 2: End-to-end check:** fetch chapters 34–35, then run `translate --from 34 --to 35`.
  - Expect: both chapters `READY` or `HELD` with reasons.
  - View both sheets and compare the quality with the chapter 33 trial.
  - Record the wall time and usage per chapter.
- [ ] **Step 3:** show the owner the sheets and timings. Run `translate-pack` only after the owner says so.
- [ ] **Step 4:** delete the trial's scratch scripts (see "What this replaces").

---

## Execution order

- **Run in parallel:** Tasks 1, 2 and 3 are independent and can run side by side.
- **Run in sequence:** Task 4 needs all three; Task 5 needs only the work-folder contract; then Task 6, then Task 7.
- **Before work starts:** the owner approves the plan, then the branch `feat/translate` is created from `main`. The uncommitted `.gitignore` and `AGENTS.md` changes on `main` (the `SOURCES.local.md` pointer) are a separate question to the owner and are not mixed into this branch.
