package translate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeHelpers stands in for the Swift helpers. OCR gives every page one
// line unless lines names the page; Letter copies src to dst and reports
// each bubble as fitting unless fit says otherwise.
type fakeHelpers struct {
	mu       sync.Mutex
	lines    map[string][]Line // by page file name
	fit      func(page string, n int, b LetterBubble) bool
	ocrs     int
	letters  map[string]int // by page file name
	lettered map[string][]LetterBubble
	sheets   int
}

func (f *fakeHelpers) OCR(_ context.Context, lang string, pages []string) ([]PageLines, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if lang != SourceLang {
		return nil, errors.New("wrong language " + lang)
	}
	f.ocrs++
	var out []PageLines
	for _, p := range pages {
		name := filepath.Base(p)
		lines, ok := f.lines[name]
		if !ok {
			lines = []Line{{X: 10, Y: 10, W: 100, H: 20, Text: "HELLO THERE"}}
		}
		out = append(out, PageLines{Page: name, Width: 800, Height: 1200, Lines: lines})
	}
	return out, nil
}

func (f *fakeHelpers) Letter(_ context.Context, src, dst string, bubbles []LetterBubble) ([]Fit, error) {
	// Like render, only JPEG and PNG destinations can be written.
	switch strings.ToLower(filepath.Ext(dst)) {
	case ".jpg", ".jpeg", ".png":
	default:
		return nil, errors.New("cannot write " + filepath.Base(dst))
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	name := filepath.Base(src)
	if f.letters == nil {
		f.letters = map[string]int{}
		f.lettered = map[string][]LetterBubble{}
	}
	f.letters[name]++
	f.lettered[name] = bubbles
	var fits []Fit
	for _, b := range bubbles {
		ok := f.fit == nil || f.fit(name, f.letters[name], b)
		fits = append(fits, Fit{ID: b.ID, Size: 12, Fit: ok})
	}
	return fits, nil
}

func (f *fakeHelpers) Sheet(_ context.Context, pages []string, dst string) error {
	for _, p := range pages {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	f.mu.Lock()
	f.sheets++
	f.mu.Unlock()
	return os.WriteFile(dst, []byte("sheet"), 0o644)
}

func (f *fakeHelpers) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.ocrs + f.sheets
	for _, c := range f.letters {
		n += c
	}
	return n
}

// fakeTranslator takes each hint group as one block, translated as
// "VI " + its lines' text, unless blocks is set; skip is keyed by hint.
// It returns a canned review. failDir and failReview make it fail.
type fakeTranslator struct {
	mu         sync.Mutex
	translates int
	reviews    int
	skip       map[string]bool
	blocks     func([]TextLine) []Block
	review     ReviewResult
	failDir    string
	failReview bool
	translated TranslateRequest // the last translate request
	reviewed   ReviewRequest    // the last review request
}

func (f *fakeTranslator) Translate(_ context.Context, r TranslateRequest) ([]Block, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.translates++
	f.translated = r
	if r.Style == "" {
		return nil, errors.New("no style")
	}
	if f.failDir != "" && filepath.Base(r.Dir) == f.failDir {
		return nil, errors.New("usage limit reached")
	}
	if f.blocks != nil {
		return f.blocks(r.Lines), nil
	}
	var out []Block
	at := map[string]int{}
	for _, l := range r.Lines {
		i, ok := at[l.Hint]
		if !ok {
			i = len(out)
			at[l.Hint] = i
			out = append(out, Block{VI: "VI", Skip: f.skip[l.Hint]})
		}
		out[i].Lines = append(out[i].Lines, l.ID)
		out[i].VI += " " + l.Text
	}
	return out, nil
}

func (f *fakeTranslator) Review(_ context.Context, r ReviewRequest) (ReviewResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reviews++
	f.reviewed = r
	if f.failReview {
		return ReviewResult{}, errors.New("review failed")
	}
	if len(r.Texts) != len(r.Bubbles) {
		return ReviewResult{}, errors.New("review request is missing texts")
	}
	return f.review, nil
}

// fixture makes an input root with the given chapters, each holding the
// named pages, and a work root holding style.md.
func fixture(t *testing.T, chapters map[string][]string) (pages, work string) {
	t.Helper()
	root := t.TempDir()
	pages = filepath.Join(root, "pages")
	work = filepath.Join(root, "work")
	for ch, names := range chapters {
		dir := filepath.Join(pages, ch)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(dir, n), []byte("image "+ch+"/"+n), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "style.md"), []byte("# Sample Manga\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return pages, work
}

func runFakes(t *testing.T, pages, work string, h *fakeHelpers, tr *fakeTranslator, from, to float64) []ChapterStatus {
	t.Helper()
	sts, err := Run(context.Background(), Opts{
		Pages: pages, Work: work, From: from, To: to,
		Helpers: h, Translator: tr,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return sts
}

func onDisk(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	return err == nil
}

func readTexts(t *testing.T, path string) map[string]Text {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var texts []Text
	if err := json.Unmarshal(data, &texts); err != nil {
		t.Fatal(err)
	}
	m := map[string]Text{}
	for _, x := range texts {
		m[x.ID] = x
	}
	return m
}

func TestRun_FullChapterBecomesReady(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg", "002.jpg", ".DS_Store", "notes.txt"}})
	h, tr := &fakeHelpers{}, &fakeTranslator{}
	sts := runFakes(t, pages, work, h, tr, 0, 0)

	if len(sts) != 1 || sts[0].State != "ready" || sts[0].Folder != "chap-0001" {
		t.Fatalf("statuses = %+v", sts)
	}
	dir := filepath.Join(work, "chap-0001")
	for _, f := range []string{"READY", "ocr.json", "lines.json", "bubbles.json", "vi.json", "fit.json", "review.json", "sheet.jpg", ".rendered"} {
		if !onDisk(t, filepath.Join(dir, f)) {
			t.Errorf("%s missing", f)
		}
	}
	out, err := os.ReadDir(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Errorf("out has %d files, want 2", len(out))
	}
	if tr.translates != 1 || tr.reviews != 1 {
		t.Errorf("translate %d, review %d; want 1 each", tr.translates, tr.reviews)
	}
	if got := h.lettered["001.jpg"]; len(got) != 1 || got[0].ID != "001-01" || got[0].Text != "VI HELLO THERE" {
		t.Errorf("lettered = %+v", got)
	}
}

func TestRun_ResumesAfterTranslate(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	sts := runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{failReview: true}, 0, 0)
	dir := filepath.Join(work, "chap-0001")
	if sts[0].State != "failed" || sts[0].Err == nil || !onDisk(t, filepath.Join(dir, "error.txt")) {
		t.Fatalf("first run: %+v", sts)
	}

	tr := &fakeTranslator{}
	sts = runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)
	if sts[0].State != "ready" {
		t.Fatalf("second run: %+v", sts)
	}
	if tr.translates != 0 || tr.reviews != 1 {
		t.Errorf("translate %d, review %d; want 0 and 1", tr.translates, tr.reviews)
	}
	if onDisk(t, filepath.Join(dir, "error.txt")) {
		t.Error("error.txt left after success")
	}
}

func TestRun_PartFileIsNotAFinishedStep(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	dir := filepath.Join(work, "chap-0001")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vi.json.part"), []byte("[{"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := &fakeTranslator{}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)
	if sts[0].State != "ready" || tr.translates != 1 {
		t.Fatalf("state %s, translates %d", sts[0].State, tr.translates)
	}
}

func TestRun_ReviewFixIsAppliedAndRelettered(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg", "002.jpg"}})
	h := &fakeHelpers{}
	tr := &fakeTranslator{review: ReviewResult{Fixes: []Fix{{ID: "002-01", VI: "FIXED", Reason: "tone"}}}}
	sts := runFakes(t, pages, work, h, tr, 0, 0)

	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	texts := readTexts(t, filepath.Join(work, "chap-0001", "vi.json"))
	if texts["002-01"].VI != "FIXED" {
		t.Errorf("vi.json 002-01 = %+v", texts["002-01"])
	}
	if h.letters["002.jpg"] != 2 {
		t.Errorf("002.jpg lettered %d times, want 2", h.letters["002.jpg"])
	}
	if got := h.lettered["002.jpg"]; len(got) != 1 || got[0].Text != "FIXED" {
		t.Errorf("last lettering of 002.jpg = %+v", got)
	}
	if tr.reviews != 1 {
		t.Errorf("review called %d times, want 1", tr.reviews)
	}
}

func TestRun_ReviewFixUnskipsBubble(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	h := &fakeHelpers{}
	tr := &fakeTranslator{
		skip:   map[string]bool{"001-01": true},
		review: ReviewResult{Fixes: []Fix{{ID: "001-01", VI: "XIN CHÀO"}}},
	}
	runFakes(t, pages, work, h, tr, 0, 0)

	texts := readTexts(t, filepath.Join(work, "chap-0001", "vi.json"))
	if x := texts["001-01"]; x.Skip || x.VI != "XIN CHÀO" {
		t.Errorf("vi.json 001-01 = %+v", x)
	}
	if got := h.lettered["001.jpg"]; len(got) != 1 || got[0].Text != "XIN CHÀO" {
		t.Errorf("lettered = %+v", got)
	}
}

func TestRun_HoldWritesReasons(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	tr := &fakeTranslator{review: ReviewResult{Hold: true, Reasons: []string{"names differ from style", "page 3 unreadable"}}}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)

	if sts[0].State != "held" || len(sts[0].Reasons) != 2 {
		t.Fatalf("statuses = %+v", sts)
	}
	body, err := os.ReadFile(filepath.Join(work, "chap-0001", "HELD"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "names differ from style\npage 3 unreadable\n" {
		t.Errorf("HELD = %q", body)
	}
	if onDisk(t, filepath.Join(work, "chap-0001", "READY")) {
		t.Error("READY written for a held chapter")
	}
}

func TestRun_StillOverflowingAfterFixIsHeld(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	h := &fakeHelpers{fit: func(_ string, n int, _ LetterBubble) bool { return n < 2 }}
	tr := &fakeTranslator{review: ReviewResult{Fixes: []Fix{{ID: "001-01", VI: "A MUCH LONGER LINE"}}}}
	sts := runFakes(t, pages, work, h, tr, 0, 0)

	if sts[0].State != "held" {
		t.Fatalf("statuses = %+v", sts)
	}
	if len(sts[0].Reasons) != 1 || !strings.Contains(sts[0].Reasons[0], "001-01") {
		t.Errorf("reasons = %q", sts[0].Reasons)
	}
	body, _ := os.ReadFile(filepath.Join(work, "chap-0001", "HELD"))
	if !strings.Contains(string(body), "bubble 001-01 does not fit") {
		t.Errorf("HELD = %q", body)
	}
}

func TestRun_PageWithoutTextIsCopied(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg", "002.png"}})
	h := &fakeHelpers{lines: map[string][]Line{"002.png": nil}}
	sts := runFakes(t, pages, work, h, &fakeTranslator{}, 0, 0)

	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	want, _ := os.ReadFile(filepath.Join(pages, "chap-0001", "002.png"))
	got, err := os.ReadFile(filepath.Join(work, "chap-0001", "out", "002.png"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("out/002.png = %q, %v; want %q", got, err, want)
	}
	if h.letters["002.png"] != 0 {
		t.Errorf("a page without text was lettered")
	}
}

func TestRun_TranslatorErrorFailsOnlyThatChapter(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}, "chap-0002": {"001.jpg"}})
	var log bytes.Buffer
	sts, err := Run(context.Background(), Opts{
		Pages: pages, Work: work, Helpers: &fakeHelpers{},
		Translator: &fakeTranslator{failDir: "chap-0001"}, Log: &log,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sts) != 2 || sts[0].Folder != "chap-0001" || sts[1].Folder != "chap-0002" {
		t.Fatalf("statuses = %+v", sts)
	}
	if sts[0].State != "failed" || sts[0].Err == nil {
		t.Errorf("chap-0001 = %+v", sts[0])
	}
	body, err := os.ReadFile(filepath.Join(work, "chap-0001", "error.txt"))
	if err != nil || !strings.Contains(string(body), "usage limit reached") {
		t.Errorf("error.txt = %q, %v", body, err)
	}
	if sts[1].State != "ready" {
		t.Errorf("chap-0002 = %+v", sts[1])
	}
	if !strings.Contains(log.String(), "chap-0001 failed: ") || !strings.Contains(log.String(), "chap-0002 ready\n") {
		t.Errorf("log = %q", log.String())
	}
}

func TestRun_MissingStyleIsSetupError(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	style := filepath.Join(work, "style.md")
	if err := os.Remove(style); err != nil {
		t.Fatal(err)
	}
	_, err := Run(context.Background(), Opts{Pages: pages, Work: work, Helpers: &fakeHelpers{}, Translator: &fakeTranslator{}})
	if err == nil || !strings.Contains(err.Error(), style) {
		t.Fatalf("err = %v, want one naming %s", err, style)
	}
	if entries, _ := os.ReadDir(work); len(entries) != 0 {
		t.Errorf("work folder has %d entries, want none", len(entries))
	}
}

func TestRun_NoChaptersIsSetupError(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	_, err := Run(context.Background(), Opts{Pages: pages, Work: work, From: 5, Helpers: &fakeHelpers{}, Translator: &fakeTranslator{}})
	if err == nil {
		t.Fatal("no error for an empty range")
	}
}

func TestRun_RangeFilters(t *testing.T) {
	pages, work := fixture(t, map[string][]string{
		"chap-0033": {"001.jpg"}, "chap-0034": {"001.jpg"}, "chap-0034-5": {"001.jpg"},
		"chap-0035": {"001.jpg"}, "chap-0036": {"001.jpg"}, "extras": {"001.jpg"},
	})
	sts := runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{}, 34, 35)

	var got []string
	for _, s := range sts {
		got = append(got, s.Folder)
	}
	if strings.Join(got, ",") != "chap-0034,chap-0034-5,chap-0035" {
		t.Errorf("processed %v", got)
	}
	for _, ch := range []string{"chap-0033", "chap-0036", "extras"} {
		if onDisk(t, filepath.Join(work, ch)) {
			t.Errorf("%s was processed", ch)
		}
	}
}

func TestRun_DoneChapterIsSkipped(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	dir := filepath.Join(work, "chap-0001")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "READY"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	h, tr := &fakeHelpers{}, &fakeTranslator{}
	sts := runFakes(t, pages, work, h, tr, 0, 0)
	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	if h.calls() != 0 || tr.translates+tr.reviews != 0 {
		t.Errorf("a done chapter made %d helper and %d translator calls", h.calls(), tr.translates+tr.reviews)
	}
}

func TestRun_WebpAndGifPagesAreLetteredAsPNG(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.webp", "002.gif"}})
	h := &fakeHelpers{lines: map[string][]Line{"002.gif": nil}}
	tr := &fakeTranslator{}
	sts := runFakes(t, pages, work, h, tr, 0, 0)

	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	out, err := os.ReadDir(filepath.Join(work, "chap-0001", "out"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range out {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "001.png,002.gif" {
		t.Errorf("out = %v, want [001.png 002.gif]", names)
	}
	if got := tr.reviewed.OutNames["001.webp"]; got != "001.png" {
		t.Errorf("review OutNames[001.webp] = %q, want 001.png", got)
	}
}

func TestRun_PagesSharingAStemFail(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg", "001.png"}})
	tr := &fakeTranslator{}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)

	if sts[0].State != "failed" || sts[0].Err == nil || !strings.Contains(sts[0].Err.Error(), "001.jpg and 001.png") {
		t.Fatalf("statuses = %+v", sts)
	}
	if tr.translates != 0 {
		t.Error("a chapter with clashing pages was translated")
	}
}

// writeWorkJSON replaces one of a chapter's step outputs.
func writeWorkJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRun_StaleTextsFailTheChapter(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{failReview: true}, 0, 0)
	dir := filepath.Join(work, "chap-0001")
	// vi.json left from an earlier grouping of the bubbles.
	writeWorkJSON(t, filepath.Join(dir, "vi.json"), []Text{{ID: "001-01", VI: "A"}, {ID: "001-02", VI: "B"}})

	tr := &fakeTranslator{}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)
	if sts[0].State != "failed" || sts[0].Err == nil ||
		!strings.Contains(sts[0].Err.Error(), "vi.json does not match bubbles.json; delete vi.json and later outputs to retranslate") {
		t.Fatalf("statuses = %+v", sts)
	}
	if tr.reviews != 0 {
		t.Error("stale texts were sent for review")
	}
}

func TestRun_StaleReviewFixFailsTheChapter(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{failReview: true}, 0, 0)
	dir := filepath.Join(work, "chap-0001")
	writeWorkJSON(t, filepath.Join(dir, "review.json"), ReviewResult{Fixes: []Fix{{ID: "007-01", VI: "X"}}})

	sts := runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{}, 0, 0)
	if sts[0].State != "failed" || sts[0].Err == nil || !strings.Contains(sts[0].Err.Error(), "007-01") ||
		!strings.Contains(sts[0].Err.Error(), "review.json does not match bubbles.json") {
		t.Fatalf("statuses = %+v", sts)
	}
	if onDisk(t, filepath.Join(dir, "READY")) {
		t.Error("READY written with a stale review")
	}
}

func TestRun_NotesWithoutHoldAreReady(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	tr := &fakeTranslator{review: ReviewResult{Reasons: []string{"page 2: one sound effect left in English"}}}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)

	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	body, err := os.ReadFile(filepath.Join(work, "chap-0001", "NOTES"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "page 2: one sound effect left in English\n" {
		t.Errorf("NOTES = %q", body)
	}
}

func TestRun_EmptyReviewFixSkipsBubble(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	h := &fakeHelpers{}
	tr := &fakeTranslator{review: ReviewResult{Fixes: []Fix{{ID: "001-01", VI: ""}}}}
	sts := runFakes(t, pages, work, h, tr, 0, 0)

	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	if x := readTexts(t, filepath.Join(work, "chap-0001", "vi.json"))["001-01"]; !x.Skip {
		t.Errorf("vi.json 001-01 = %+v, want skipped", x)
	}
}

func TestRun_TranslatorDecidesTheBlocks(t *testing.T) {
	// Group joins the two stacked lines; the translator splits them into
	// a title and a caption, and they are lettered apart.
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	h := &fakeHelpers{lines: map[string][]Line{"001.jpg": stack(100, []float64{100, 122}, []string{"TITLE", "CAPTION"})}}
	tr := &fakeTranslator{blocks: func(ls []TextLine) []Block {
		return []Block{{Lines: []string{ls[1].ID}, VI: "CHÚ THÍCH"}, {Lines: []string{ls[0].ID}, VI: "TỰA"}}
	}}
	sts := runFakes(t, pages, work, h, tr, 0, 0)
	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	got := tr.translated.Lines
	if len(got) != 2 || got[0].ID != "001-L01" || got[1].ID != "001-L02" ||
		got[0].Hint != "001-01" || got[1].Hint != "001-01" || got[0].Text != "TITLE" {
		t.Fatalf("translate request lines = %+v", got)
	}
	lettered := h.lettered["001.jpg"]
	if len(lettered) != 2 || lettered[0].ID != "001-01" || lettered[0].Text != "TỰA" ||
		lettered[1].ID != "001-02" || lettered[1].Text != "CHÚ THÍCH" || lettered[1].Box != [4]float64{100, 122, 80, 20} {
		t.Errorf("lettered = %+v", lettered)
	}
	var stored []TextLine
	data, err := os.ReadFile(filepath.Join(work, "chap-0001", "lines.json"))
	if err != nil || json.Unmarshal(data, &stored) != nil || len(stored) != 2 {
		t.Errorf("lines.json = %s, %v", data, err)
	}
}

func TestRun_BadBlocksFailTheChapter(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	tr := &fakeTranslator{blocks: func([]TextLine) []Block { return nil }}
	sts := runFakes(t, pages, work, &fakeHelpers{}, tr, 0, 0)
	if sts[0].State != "failed" || sts[0].Err == nil || !strings.Contains(sts[0].Err.Error(), "missing line ids 001-L01") {
		t.Fatalf("statuses = %+v", sts)
	}
	for _, f := range []string{"bubbles.json", "vi.json"} {
		if onDisk(t, filepath.Join(work, "chap-0001", f)) {
			t.Errorf("%s written for bad blocks", f)
		}
	}
}

func TestRun_SkippedPageIsCopiedUnchanged(t *testing.T) {
	// The translator leaves the cover alone: every line on it is skipped.
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg", "002.jpg"}})
	h := &fakeHelpers{lines: map[string][]Line{"001.jpg": {
		{X: 10, Y: 10, W: 300, H: 60, Text: "TITLE"},
		{X: 10, Y: 900, W: 200, H: 20, Text: "VOLUME 1"},
	}}}
	tr := &fakeTranslator{blocks: func(ls []TextLine) []Block {
		var out []Block
		for _, l := range ls {
			out = append(out, Block{Lines: []string{l.ID}, VI: "VI " + l.Text, Skip: l.Page == "001.jpg"})
		}
		return out
	}}
	sts := runFakes(t, pages, work, h, tr, 0, 0)
	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	want, _ := os.ReadFile(filepath.Join(pages, "chap-0001", "001.jpg"))
	got, err := os.ReadFile(filepath.Join(work, "chap-0001", "out", "001.jpg"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("out/001.jpg = %q, %v; want %q", got, err, want)
	}
	if h.letters["001.jpg"] != 0 || h.letters["002.jpg"] != 1 {
		t.Errorf("letters = %v, want only 002.jpg", h.letters)
	}
}

func TestRun_OldFormatChapterIsNotRetranslated(t *testing.T) {
	// A chapter translated before lines.json existed: bubbles.json from
	// Group with no line ids, vi.json, and no lines.json.
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{failReview: true}, 0, 0)
	dir := filepath.Join(work, "chap-0001")
	if err := os.Remove(filepath.Join(dir, "lines.json")); err != nil {
		t.Fatal(err)
	}
	writeWorkJSON(t, filepath.Join(dir, "bubbles.json"), []Bubble{{ID: "001-01", Page: "001.jpg", Box: [4]float64{10, 10, 100, 20}, LineHeight: 20, EN: "HELLO THERE"}})
	writeWorkJSON(t, filepath.Join(dir, "vi.json"), []Text{{ID: "001-01", VI: "CŨ"}})
	if err := os.Remove(filepath.Join(dir, ".rendered")); err != nil {
		t.Fatal(err)
	}

	h, tr := &fakeHelpers{}, &fakeTranslator{}
	sts := runFakes(t, pages, work, h, tr, 0, 0)
	if sts[0].State != "ready" {
		t.Fatalf("statuses = %+v", sts)
	}
	if tr.translates != 0 || tr.reviews != 1 {
		t.Errorf("translate %d, review %d; want 0 and 1", tr.translates, tr.reviews)
	}
	if onDisk(t, filepath.Join(dir, "lines.json")) {
		t.Error("lines.json written for an old-format chapter")
	}
	if got := h.lettered["001.jpg"]; len(got) != 1 || got[0].Text != "CŨ" {
		t.Errorf("lettered = %+v", got)
	}
}

func TestRun_LinesWithoutTextsAreTranslatedOnce(t *testing.T) {
	pages, work := fixture(t, map[string][]string{"chap-0001": {"001.jpg"}})
	sts := runFakes(t, pages, work, &fakeHelpers{}, &fakeTranslator{failDir: "chap-0001"}, 0, 0)
	dir := filepath.Join(work, "chap-0001")
	if sts[0].State != "failed" || !onDisk(t, filepath.Join(dir, "lines.json")) || onDisk(t, filepath.Join(dir, "vi.json")) {
		t.Fatalf("first run: %+v", sts)
	}
	// The stored lines are what the translator gets on resume.
	writeWorkJSON(t, filepath.Join(dir, "lines.json"), []TextLine{
		{ID: "001-L01", Page: "001.jpg", Box: [4]float64{10, 10, 100, 20}, Text: "STORED", Hint: "001-01"},
	})

	h, tr := &fakeHelpers{}, &fakeTranslator{}
	sts = runFakes(t, pages, work, h, tr, 0, 0)
	if sts[0].State != "ready" || tr.translates != 1 || h.ocrs != 0 {
		t.Fatalf("second run: %+v, translates %d, ocrs %d", sts, tr.translates, h.ocrs)
	}
	if got := h.lettered["001.jpg"]; len(got) != 1 || got[0].Text != "VI STORED" {
		t.Errorf("lettered = %+v", got)
	}
}
