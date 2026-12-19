package translate

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	_ "image/jpeg"

	"golang.org/x/text/unicode/norm"
)

var (
	sharedToolsOnce sync.Once
	sharedTools     Tools
	sharedToolsErr  error
)

// skipWithoutSwiftc skips a test on machines without the Xcode
// command-line tools; the helpers cannot be built there.
func skipWithoutSwiftc(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc not installed")
	}
}

// needTools builds the helpers once per test binary in the user cache,
// so only TestEnsureTools pays for a fresh compile.
func needTools(t *testing.T) Tools {
	t.Helper()
	skipWithoutSwiftc(t)
	sharedToolsOnce.Do(func() {
		sharedTools, sharedToolsErr = EnsureTools(context.Background())
	})
	if sharedToolsErr != nil {
		t.Fatalf("EnsureTools: %v", sharedToolsErr)
	}
	return sharedTools
}

func writeGreyPNG(t *testing.T, path string, w, h int, grey uint8) {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = grey
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// greysIn returns the luminance (0–1) of every pixel inside box, sorted.
func greysIn(t *testing.T, path string, box [4]float64) []float64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []float64
	for y := int(box[1]); y < int(box[1]+box[3]); y++ {
		for x := int(box[0]); x < int(box[0]+box[2]); x++ {
			g := color.GrayModel.Convert(img.At(x, y)).(color.Gray)
			out = append(out, float64(g.Y)/255)
		}
	}
	sort.Float64s(out)
	return out
}

func TestEnsureTools_CompilesOnceAndCaches(t *testing.T) {
	skipWithoutSwiftc(t)
	root := t.TempDir()
	first, err := ensureToolsIn(t.Context(), root)
	if err != nil {
		t.Fatalf("first build: %v", err)
	}
	before := map[string]os.FileInfo{}
	for _, bin := range []string{first.ocr, first.render} {
		fi, err := os.Stat(bin)
		if err != nil {
			t.Fatalf("binary missing: %v", err)
		}
		before[bin] = fi
	}
	second, err := ensureToolsIn(t.Context(), root)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if second != first {
		t.Fatalf("paths changed: %+v then %+v", first, second)
	}
	for bin, fi := range before {
		now, err := os.Stat(bin)
		if err != nil {
			t.Fatal(err)
		}
		if !now.ModTime().Equal(fi.ModTime()) {
			t.Errorf("%s was rebuilt", bin)
		}
	}
	if !strings.HasPrefix(first.ocr, filepath.Join(root, sourceHash())) {
		t.Errorf("ocr not under the source-hash folder: %s", first.ocr)
	}
}

func TestRender_LettersAndOCRReadsItBack(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "001.png")
	writeGreyPNG(t, src, 800, 400, 255)
	fits, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: [4]float64{100, 100, 300, 120}, LineHeight: 20, Text: "XIN CHÀO CÁC BẠN"},
	})
	if err != nil {
		t.Fatalf("Letter: %v", err)
	}
	if len(fits) != 1 || fits[0].ID != "a" || !fits[0].Fit {
		t.Fatalf("fits = %+v, want one fitting bubble a", fits)
	}
	pages, err := tools.OCR(t.Context(), "vi-VT", []string{dst})
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}
	if len(pages) != 1 || pages[0].Page != "001.png" || pages[0].Width != 800 || pages[0].Height != 400 {
		t.Fatalf("pages = %+v", pages)
	}
	want := norm.NFC.String("CHÀO")
	var texts []string
	for _, l := range pages[0].Lines {
		texts = append(texts, l.Text)
		if strings.Contains(strings.ToUpper(norm.NFC.String(l.Text)), want) {
			return
		}
	}
	t.Fatalf("no line contains CHÀO; got %q", texts)
}

func TestRender_DarkPanelUsesWhiteText(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	writeGreyPNG(t, src, 800, 400, 51) // 0.2 grey
	box := [4]float64{100, 100, 300, 120}
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: box, LineHeight: 20, Text: "XIN CHÀO CÁC BẠN"},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
	greys := greysIn(t, dst, box)
	if brightest := greys[len(greys)-1]; brightest <= 0.9 {
		t.Errorf("brightest pixel %.2f, want white text (> 0.9)", brightest)
	}
	if median := greys[len(greys)/2]; median >= 0.5 {
		t.Errorf("median %.2f, want the panel's dark grey kept (< 0.5)", median)
	}
}

func TestRender_OverlongTextReportsNoFit(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.jpg")
	writeGreyPNG(t, src, 400, 300, 255)
	text := strings.TrimSpace(strings.Repeat("CHỮ DÀI QUÁ ", 25)) // ~300 characters
	fits, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "long", Box: [4]float64{100, 100, 40, 20}, LineHeight: 20, Text: text},
	})
	if err != nil {
		t.Fatalf("Letter: %v", err)
	}
	if len(fits) != 1 || fits[0].Fit || fits[0].Size != 7 {
		t.Fatalf("fits = %+v, want Fit:false at size 7", fits)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Errorf(".jpg destination is not a JPEG: % X", data[:min(len(data), 4)])
	}
}

func TestOCR_ReturnsPixelBoxesTopLeft(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "page.png")
	const w, h = 800, 900
	writeGreyPNG(t, src, w, h, 255)
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "top", Box: [4]float64{100, 60, 500, 120}, LineHeight: 24, Text: "HELLO THERE FRIENDS"},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
	pages, err := tools.OCR(t.Context(), SourceLang, []string{dst})
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}
	if len(pages) != 1 || len(pages[0].Lines) == 0 {
		t.Fatalf("no lines recognised: %+v", pages)
	}
	for _, l := range pages[0].Lines {
		if l.Y >= h/3 {
			t.Errorf("line %q at y=%.0f, want it in the top third (< %d)", l.Text, l.Y, h/3)
		}
		if l.W <= 0 || l.H <= 0 {
			t.Errorf("line %q has an empty box: %+v", l.Text, l)
		}
	}
}

func TestSheet_WritesJPEG(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	var pages []string
	for i, size := range [][2]int{{800, 1200}, {600, 600}, {1000, 700}} {
		p := filepath.Join(dir, []string{"001.png", "002.png", "003.png"}[i])
		writeGreyPNG(t, p, size[0], size[1], 200)
		pages = append(pages, p)
	}
	dst := filepath.Join(dir, "sheet.jpg")
	if err := tools.Sheet(t.Context(), pages, dst); err != nil {
		t.Fatalf("Sheet: %v", err)
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Fatalf("sheet is not a JPEG: % X", data[:min(len(data), 4)])
	}
}

func TestLetter_HelperFailureNamesPage(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	_, err := tools.Letter(t.Context(), filepath.Join(dir, "missing.png"), filepath.Join(dir, "out.png"), nil)
	if err == nil || !strings.Contains(err.Error(), "missing.png") {
		t.Fatalf("err = %v, want one naming the page", err)
	}
}

func writeClearPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRender_TransparentPageLettersOnWhite(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	writeClearPNG(t, src, 800, 400)
	box := [4]float64{100, 100, 300, 120}
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: box, LineHeight: 20, Text: "XIN CHÀO CÁC BẠN"},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
	greys := greysIn(t, dst, box)
	if median := greys[len(greys)/2]; median <= 0.9 {
		t.Errorf("box median %.2f, want white (> 0.9)", median)
	}
}

func TestSheet_TransparentPageIsWhite(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	page := filepath.Join(dir, "001.png")
	writeClearPNG(t, page, 400, 400)
	dst := filepath.Join(dir, "sheet.png")
	if err := tools.Sheet(t.Context(), []string{page}, dst); err != nil {
		t.Fatalf("Sheet: %v", err)
	}
	// A PNG sheet keeps any transparency the drawing leaves. The page
	// fills a 360 px cell 12 px in from the top left.
	if median := greysIn(t, dst, [4]float64{40, 40, 300, 300})[45000]; median <= 0.9 {
		t.Errorf("cell median %.2f, want white (> 0.9)", median)
	}
}

func TestSheet_TallPageIsCapped(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	page := filepath.Join(dir, "001.png")
	writeGreyPNG(t, page, 100, 40000, 200) // scaled to 360 wide, 144,000 px tall
	dst := filepath.Join(dir, "sheet.jpg")
	if err := tools.Sheet(t.Context(), []string{page}, dst); err != nil {
		t.Fatalf("Sheet: %v", err)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Height > 2000 {
		t.Errorf("sheet is %d px tall, want the cell capped near 3 × 360", cfg.Height)
	}
}
