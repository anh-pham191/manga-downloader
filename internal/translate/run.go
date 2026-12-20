package translate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Helpers recognises text on pages, letters translated text into them
// and draws contact sheets. Tools implements it; tests use a fake.
type Helpers interface {
	OCR(ctx context.Context, lang string, pages []string) ([]PageLines, error)
	Letter(ctx context.Context, src, dst string, bubbles []LetterBubble) ([]Fit, error)
	Sheet(ctx context.Context, pages []string, dst string) error
}

// Opts configures one Run.
type Opts struct {
	Pages, Work string  // input root (chap-NNNN/ folders) and work root (holds style.md)
	From, To    float64 // inclusive chapter range; 0 leaves that side open
	Concurrency int     // chapters worked on at once; 0 means 2
	Helpers     Helpers
	Translator  Translator
	Log         io.Writer // one line per finished chapter; may be nil
}

// Chapter states reported in ChapterStatus.State.
const (
	StateReady  = "ready"
	StateHeld   = "held"
	StateFailed = "failed"
)

// ChapterStatus is how one chapter ended. Reasons explains a held
// chapter; Err is set for a failed one.
type ChapterStatus struct {
	Folder, State string
	Reasons       []string
	Err           error
}

// Files in a chapter's work folder. See AGENTS.md for the contract.
const (
	srcDir       = "src"
	outDir       = "out"
	copiedMark   = ".copied"
	renderedMark = ".rendered"
	ocrFile      = "ocr.json"
	linesFile    = "lines.json"
	bubblesFile  = "bubbles.json"
	viFile       = "vi.json"
	fitFile      = "fit.json"
	reviewFile   = "review.json"
	sheetFile    = "sheet.jpg"
	readyFile    = "READY"
	notesFile    = "NOTES"
	heldFile     = "HELD"
	packedFile   = "PACKED"
	errorFile    = "error.txt"
	partSuffix   = ".part"
)

var chapterName = regexp.MustCompile(`^chap-(\d+)(?:-(\d+))?$`)

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}

// Run works through every chapter folder under o.Pages in the range,
// resuming each from the last step whose output exists. A chapter's
// failure is reported in its status and does not stop the others; the
// error is only for setup faults: no style.md, or no chapters to do.
// Statuses are sorted by folder name. Once ctx is cancelled no new
// chapter starts; those not started are reported failed.
func Run(ctx context.Context, o Opts) ([]ChapterStatus, error) {
	stylePath := filepath.Join(o.Work, "style.md")
	style, err := os.ReadFile(stylePath)
	if err != nil {
		return nil, fmt.Errorf("translate needs the series style file %s: %w", stylePath, err)
	}
	chapters, err := listChapters(o.Pages, o.From, o.To)
	if err != nil {
		return nil, err
	}
	if len(chapters) == 0 {
		return nil, fmt.Errorf("no chap-NNNN folders in %s within the chapter range", o.Pages)
	}

	workers := o.Concurrency
	if workers <= 0 {
		workers = 2
	}
	var logMu sync.Mutex
	logf := func(format string, args ...any) {
		if o.Log == nil {
			return
		}
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(o.Log, format, args...)
	}

	statuses := make([]ChapterStatus, len(chapters))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				c := chapter{o: o, style: string(style), name: chapters[i],
					in: filepath.Join(o.Pages, chapters[i]), dir: filepath.Join(o.Work, chapters[i])}
				st := c.run(ctx)
				statuses[i] = st
				switch st.State {
				case StateReady:
					logf("%s ready\n", st.Folder)
				case StateHeld:
					logf("%s held: %s\n", st.Folder, strings.Join(st.Reasons, "; "))
				default:
					logf("%s failed: %v\n", st.Folder, st.Err)
				}
			}
		}()
	}
	next := 0
feed:
	for ; next < len(chapters); next++ {
		select {
		case jobs <- next:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	for i := next; i < len(chapters); i++ {
		statuses[i] = ChapterStatus{Folder: chapters[i], State: StateFailed, Err: ctx.Err()}
	}
	return statuses, nil
}

// listChapters returns the chapter folder names in root within
// [from, to], sorted by name. A zero bound is open.
func listChapters(root string, from, to float64) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_, n, ok := chapterNumber(e.Name())
		if !ok || !inRange(n, from, to) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names, nil
}

// chapterNumber reads the published number from a chapter folder name,
// as text and as a value: chap-0034 is "34" and chap-0227-5 is "227.5".
func chapterNumber(name string) (string, float64, bool) {
	m := chapterName.FindStringSubmatch(name)
	if m == nil {
		return "", 0, false
	}
	s := strings.TrimLeft(m[1], "0")
	if s == "" {
		s = "0"
	}
	if m[2] != "" {
		s += "." + m[2]
	}
	n, err := strconv.ParseFloat(s, 64)
	return s, n, err == nil
}

// inRange reports whether chapter n lies in [from, to]; a bound that is
// not above zero is open.
func inRange(n, from, to float64) bool {
	return (from <= 0 || n >= from) && (to <= 0 || n <= to)
}

// chapter is one chapter's input folder and work folder.
type chapter struct {
	o     Opts
	style string
	name  string
	in    string // input folder of pages
	dir   string // work folder
}

func (c chapter) path(parts ...string) string {
	return filepath.Join(append([]string{c.dir}, parts...)...)
}

// run takes the chapter to READY or HELD, or records why it failed in
// error.txt. A chapter already marked READY or HELD is left alone.
func (c chapter) run(ctx context.Context) ChapterStatus {
	st := ChapterStatus{Folder: c.name}
	if done(c.path(readyFile)) {
		st.State = StateReady
		return st
	}
	if body, err := os.ReadFile(c.path(heldFile)); err == nil {
		st.State = StateHeld
		st.Reasons = splitLines(string(body))
		return st
	}
	if err := ctx.Err(); err != nil {
		st.State, st.Err = StateFailed, err
		return st
	}

	reasons, err := c.steps(ctx)
	if err != nil {
		st.State, st.Err = StateFailed, err
		if werr := writeAtomic(c.path(errorFile), []byte(err.Error()+"\n")); werr != nil {
			st.Err = errors.Join(err, werr)
		}
		return st
	}
	if err := os.Remove(c.path(errorFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		st.State, st.Err = StateFailed, err
		return st
	}
	if len(reasons) > 0 {
		st.State, st.Reasons = StateHeld, reasons
	} else {
		st.State = StateReady
	}
	return st
}

// steps runs every step not yet done and writes READY or HELD. It
// returns the reasons the chapter is held, if any.
func (c chapter) steps(ctx context.Context) ([]string, error) {
	if err := c.copySources(); err != nil {
		return nil, fmt.Errorf("copy pages: %w", err)
	}
	pages, err := listImages(c.path(srcDir))
	if err != nil {
		return nil, err
	}

	var lines []PageLines
	err = c.step(ocrFile, &lines, func() (any, error) {
		paths := make([]string, len(pages))
		for i, p := range pages {
			paths[i] = c.path(srcDir, p)
		}
		got, err := c.o.Helpers.OCR(ctx, SourceLang, paths)
		if err != nil {
			return nil, fmt.Errorf("ocr: %w", err)
		}
		return got, nil
	})
	if err != nil {
		return nil, err
	}

	if !done(c.path(viFile)) {
		if err := c.translate(ctx, lines); err != nil {
			return nil, err
		}
	}
	var bubbles []Bubble
	if err := readJSON(c.path(bubblesFile), &bubbles); err != nil {
		return nil, err
	}
	var texts []Text
	if err := readJSON(c.path(viFile), &texts); err != nil {
		return nil, err
	}
	if err := checkStoredTexts(bubbles, texts); err != nil {
		return nil, err
	}

	fits, err := c.render(ctx, pages, bubbles, texts)
	if err != nil {
		return nil, err
	}

	var review ReviewResult
	err = c.step(reviewFile, &review, func() (any, error) {
		if len(bubbles) == 0 {
			return ReviewResult{}, nil
		}
		return c.o.Translator.Review(ctx, ReviewRequest{
			Dir: c.dir, Style: c.style, Bubbles: bubbles, Texts: texts, Fits: fits,
			OutNames: outNames(pages, letterBubbles(bubbles, texts)),
		})
	})
	if err != nil {
		return nil, err
	}
	if err := checkStoredReview(bubbles, review); err != nil {
		return nil, err
	}

	// Applying the fixes is checked on every run, so a run interrupted
	// between the review and the re-render finishes the job. .rendered
	// goes before vi.json changes, so a stale render is never trusted.
	if fixed, changed := applyFixes(texts, review.Fixes); changed {
		if err := removeIfPresent(c.path(renderedMark)); err != nil {
			return nil, err
		}
		if err := writeJSON(c.path(viFile), fixed); err != nil {
			return nil, err
		}
		texts = fixed
		if fits, err = c.render(ctx, pages, bubbles, texts); err != nil {
			return nil, err
		}
	}

	var reasons []string
	if review.Hold {
		reasons = append(reasons, review.Reasons...)
		if len(review.Reasons) == 0 {
			reasons = append(reasons, "reviewer held the chapter")
		}
	}
	for _, f := range fits {
		if !f.Fit {
			reasons = append(reasons, fmt.Sprintf("bubble %s does not fit", f.ID))
		}
	}
	if len(reasons) > 0 {
		return reasons, writeAtomic(c.path(heldFile), []byte(strings.Join(reasons, "\n")+"\n"))
	}
	// Reasons without a hold are minor leftovers the reader can live with;
	// they are kept beside the ready chapter for the owner to skim.
	if !review.Hold && len(review.Reasons) > 0 {
		if err := writeAtomic(c.path(notesFile), []byte(strings.Join(review.Reasons, "\n")+"\n")); err != nil {
			return nil, err
		}
	}
	return nil, writeAtomic(c.path(readyFile), nil)
}

// translate writes bubbles.json and vi.json from the translator's
// blocks over the chapter's lines (lines.json, made once from the OCR).
// vi.json goes last, so it marks the step done; a chapter translated
// before lines.json existed has vi.json and never comes here.
func (c chapter) translate(ctx context.Context, ocr []PageLines) error {
	var lines []TextLine
	err := c.step(linesFile, &lines, func() (any, error) {
		if got := textLines(ocr); got != nil {
			return got, nil
		}
		return []TextLine{}, nil
	})
	if err != nil {
		return err
	}
	bubbles, texts := []Bubble{}, []Text{}
	if len(lines) > 0 {
		blocks, err := c.o.Translator.Translate(ctx, TranslateRequest{Dir: c.dir, Style: c.style, Lines: lines})
		if err != nil {
			return err
		}
		if bubbles, texts, err = buildBubbles(lines, blocks); err != nil {
			return err
		}
	}
	if err := writeJSON(c.path(bubblesFile), bubbles); err != nil {
		return err
	}
	return writeJSON(c.path(viFile), texts)
}

// step loads name into v when it exists; otherwise it runs produce, writes
// the result to name and loads that into v.
func (c chapter) step(name string, v any, produce func() (any, error)) error {
	path := c.path(name)
	if !done(path) {
		got, err := produce()
		if err != nil {
			return err
		}
		if err := writeJSON(path, got); err != nil {
			return err
		}
	}
	return readJSON(path, v)
}

// copySources copies the chapter's pages into src/ once; .copied marks
// the copy finished.
func (c chapter) copySources() error {
	if done(c.path(srcDir, copiedMark)) {
		return nil
	}
	pages, err := listImages(c.in)
	if err != nil {
		return err
	}
	if len(pages) == 0 {
		return fmt.Errorf("no pages in %s", c.in)
	}
	// Bubble ids and lettered page names come from the stem, so two
	// pages sharing one would overwrite each other.
	byStem := map[string]string{}
	for _, p := range pages {
		stem := strings.TrimSuffix(p, filepath.Ext(p))
		if other, ok := byStem[stem]; ok {
			return fmt.Errorf("%s and %s in %s share a name; rename one", other, p, c.in)
		}
		byStem[stem] = p
	}
	if err := os.MkdirAll(c.path(srcDir), 0o755); err != nil {
		return err
	}
	for _, p := range pages {
		if err := copyFile(filepath.Join(c.in, p), c.path(srcDir, p)); err != nil {
			return err
		}
	}
	return writeAtomic(c.path(srcDir, copiedMark), nil)
}

// render letters every page into out/ and writes fit.json and
// sheet.jpg, unless .rendered says the last render finished. Pages are
// lettered into out.part/, which replaces out/ only when all are done.
func (c chapter) render(ctx context.Context, pages []string, bubbles []Bubble, texts []Text) ([]Fit, error) {
	if done(c.path(renderedMark)) {
		var fits []Fit
		return fits, readJSON(c.path(fitFile), &fits)
	}
	part := c.path(outDir + partSuffix)
	if err := os.RemoveAll(part); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(part, 0o755); err != nil {
		return nil, err
	}

	byPage := letterBubbles(bubbles, texts)
	names := outNames(pages, byPage)
	fits := []Fit{}
	for _, p := range pages {
		src, dst := c.path(srcDir, p), filepath.Join(part, names[p])
		lb := byPage[p]
		if len(lb) == 0 {
			if err := copyFile(src, dst); err != nil {
				return nil, err
			}
			continue
		}
		got, err := c.o.Helpers.Letter(ctx, src, dst, lb)
		if err != nil {
			return nil, fmt.Errorf("letter %s: %w", p, err)
		}
		fits = append(fits, got...)
	}

	if err := os.RemoveAll(c.path(outDir)); err != nil {
		return nil, err
	}
	if err := os.Rename(part, c.path(outDir)); err != nil {
		return nil, err
	}
	if err := writeJSON(c.path(fitFile), fits); err != nil {
		return nil, err
	}
	out := make([]string, len(pages))
	for i, p := range pages {
		out[i] = c.path(outDir, names[p])
	}
	// The sheet's temporary name keeps .jpg last so the helper still
	// writes a JPEG.
	sheetPart := c.path("sheet" + partSuffix + ".jpg")
	if err := c.o.Helpers.Sheet(ctx, out, sheetPart); err != nil {
		return nil, fmt.Errorf("sheet: %w", err)
	}
	if err := os.Rename(sheetPart, c.path(sheetFile)); err != nil {
		return nil, err
	}
	return fits, writeAtomic(c.path(renderedMark), nil)
}

// checkStoredTexts holds vi.json to bubbles.json with the same checks
// as a fresh reply. A resumed chapter whose bubbles.json was redone after
// vi.json would otherwise letter texts onto the wrong bubbles.
func checkStoredTexts(bubbles []Bubble, texts []Text) error {
	got := make([]textJSON, len(texts))
	for i, t := range texts {
		got[i] = textJSON{ID: t.ID, VI: t.VI, Skip: t.Skip}
	}
	if _, err := checkTexts(bubbles, got); err != nil {
		return fmt.Errorf("%s does not match %s; delete %s and later outputs to retranslate: %w", viFile, bubblesFile, viFile, err)
	}
	return nil
}

// checkStoredReview holds review.json's fixes to bubbles.json, for the
// same reason as checkStoredTexts.
func checkStoredReview(bubbles []Bubble, review ReviewResult) error {
	got := reviewReply{Hold: review.Hold, Reasons: review.Reasons}
	for _, f := range review.Fixes {
		got.Fixes = append(got.Fixes, fixJSON{ID: f.ID, VI: f.VI, Reason: f.Reason})
	}
	if _, err := checkReview(bubbles, got); err != nil {
		return fmt.Errorf("%s does not match %s; delete %s and later outputs to review again: %w", reviewFile, bubblesFile, reviewFile, err)
	}
	return nil
}

// letterBubbles groups the bubbles to letter by page: every bubble with
// a text that is not skipped.
func letterBubbles(bubbles []Bubble, texts []Text) map[string][]LetterBubble {
	byID := make(map[string]Text, len(texts))
	for _, t := range texts {
		byID[t.ID] = t
	}
	byPage := map[string][]LetterBubble{}
	for _, b := range bubbles {
		t, ok := byID[b.ID]
		if !ok || t.Skip {
			continue
		}
		byPage[b.Page] = append(byPage[b.Page], LetterBubble{ID: b.ID, Box: b.Box, LineHeight: b.LineHeight, Text: t.VI})
	}
	return byPage
}

// outNames maps each source page to its file name in out/. render writes
// only JPEG and PNG, so a lettered page in any other format is written as
// <stem>.png; a page with nothing to letter is copied with its own name
// and bytes. Source stems are unique (copySources), so names never clash.
func outNames(pages []string, byPage map[string][]LetterBubble) map[string]string {
	names := make(map[string]string, len(pages))
	for _, p := range pages {
		names[p] = p
		if len(byPage[p]) == 0 {
			continue
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".jpg", ".jpeg", ".png":
		default:
			names[p] = strings.TrimSuffix(p, filepath.Ext(p)) + ".png"
		}
	}
	return names
}

// applyFixes returns texts with each fix's text in place and the bubble
// no longer skipped, and whether anything changed.
func applyFixes(texts []Text, fixes []Fix) ([]Text, bool) {
	if len(fixes) == 0 {
		return texts, false
	}
	byID := make(map[string]Fix, len(fixes))
	for _, f := range fixes {
		byID[f.ID] = f
	}
	out := make([]Text, len(texts))
	changed := false
	for i, t := range texts {
		f, ok := byID[t.ID]
		if !ok {
			out[i] = t
			continue
		}
		skip := f.VI == ""
		if t.VI != f.VI || t.Skip != skip {
			t.VI, t.Skip = f.VI, skip
			changed = true
		}
		out[i] = t
	}
	return out, changed
}

// listImages returns the names of the image files in dir, sorted,
// leaving out dotfiles and anything that is not a regular file.
func listImages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !imageExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func done(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// writeAtomic writes data to path.part and renames it into place, so a
// half-written file never looks like a finished step.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	part := path + partSuffix
	if err := os.WriteFile(part, data, 0o644); err != nil {
		return err
	}
	return os.Rename(part, path)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(data, '\n'))
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeAtomic(dst, data)
}
