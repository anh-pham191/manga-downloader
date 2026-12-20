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

// balloonOval is a black-outlined ellipse: the outline is the band between
// the outer radii and the outer radii less stroke; the inside is white.
type balloonOval struct{ cx, cy, rx, ry, stroke float64 }

// writeBalloonPNG draws a page of grey bg with an optional balloon and
// black bars standing in for lines of lettering.
func writeBalloonPNG(t *testing.T, path string, w, h int, bg uint8, oval *balloonOval, bars []image.Rectangle) {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	inEllipse := func(x, y, rx, ry float64) bool {
		dx, dy := (x+0.5-oval.cx)/rx, (y+0.5-oval.cy)/ry
		return dx*dx+dy*dy <= 1
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g := bg
			if oval != nil && inEllipse(float64(x), float64(y), oval.rx, oval.ry) {
				g = 0
				if inEllipse(float64(x), float64(y), oval.rx-oval.stroke, oval.ry-oval.stroke) {
					g = 255
				}
			}
			img.Pix[y*img.Stride+x] = g
		}
	}
	for _, bar := range bars {
		for y := bar.Min.Y; y < bar.Max.Y; y++ {
			for x := bar.Min.X; x < bar.Max.X; x++ {
				img.Pix[y*img.Stride+x] = 0
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// letterLowerBar letters a page whose bubble box covers only the lower
// of two bars, as when OCR reads one line of a balloon and misses the
// other.
func letterLowerBar(t *testing.T, src, dst string, box [4]float64) {
	t.Helper()
	tools := needTools(t)
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: box, LineHeight: 20, Text: "Ừ"},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
}

// wordsOf splits a line's bar into three words with 8 px gaps, so each
// is the size of lettering, not one dark shape as wide as the line.
func wordsOf(r image.Rectangle) []image.Rectangle {
	w := (r.Dx() - 16) / 3
	var out []image.Rectangle
	for i := 0; i < 3; i++ {
		x := r.Min.X + i*(w+8)
		out = append(out, image.Rect(x, r.Min.Y, x+w, r.Max.Y))
	}
	return out
}

// frameOf returns the four 3 px sides of a frame drawn just inside r.
func frameOf(r image.Rectangle) []image.Rectangle {
	return []image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+3),
		image.Rect(r.Min.X, r.Max.Y-3, r.Max.X, r.Max.Y),
		image.Rect(r.Min.X, r.Min.Y, r.Min.X+3, r.Max.Y),
		image.Rect(r.Max.X-3, r.Min.Y, r.Max.X, r.Max.Y),
	}
}

func rectBox(r image.Rectangle) [4]float64 {
	return [4]float64{float64(r.Min.X), float64(r.Min.Y), float64(r.Dx()), float64(r.Dy())}
}

func TestRender_ErasesWholeBalloon(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	upper, lower := image.Rect(230, 222, 370, 246), image.Rect(230, 258, 370, 282)
	bars := append(wordsOf(upper), lower)
	writeBalloonPNG(t, src, 600, 500, 255, &balloonOval{300, 252, 110, 48, 3}, bars)
	letterLowerBar(t, src, dst, rectBox(lower))

	if darkest := greysIn(t, dst, rectBox(upper))[0]; darkest <= 0.9 {
		t.Errorf("upper bar's darkest pixel %.2f, want it erased (> 0.9)", darkest)
	}
	// The outline is 3 px: rows 204–206 and 297–299, columns 190–192 and 407–409.
	for _, p := range [][2]float64{{300, 205}, {300, 298}, {191, 252}, {408, 252}} {
		if g := greysIn(t, dst, [4]float64{p[0], p[1], 1, 1})[0]; g >= 0.3 {
			t.Errorf("outline at %v is %.2f, want it kept (< 0.3)", p, g)
		}
	}
}

func TestRender_TextOnOpenArtFallsBack(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	upper, lower := image.Rect(230, 222, 370, 246), image.Rect(230, 258, 370, 282)
	writeBalloonPNG(t, src, 600, 500, 128, nil, []image.Rectangle{upper, lower})
	letterLowerBar(t, src, dst, rectBox(lower))

	greys := greysIn(t, dst, rectBox(upper))
	if brightest := greys[len(greys)-1]; brightest >= 0.3 {
		t.Errorf("upper bar's brightest pixel %.2f, want it untouched (< 0.3)", brightest)
	}
}

func TestRender_BalloonOpenToPageEdgeFallsBack(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	upper, lower := image.Rect(20, 222, 130, 246), image.Rect(20, 258, 130, 282)
	writeBalloonPNG(t, src, 600, 500, 255, &balloonOval{60, 252, 110, 48, 3}, []image.Rectangle{upper, lower})
	letterLowerBar(t, src, dst, rectBox(lower))

	greys := greysIn(t, dst, rectBox(upper))
	if brightest := greys[len(greys)-1]; brightest >= 0.3 {
		t.Errorf("upper bar's brightest pixel %.2f, want it untouched (< 0.3)", brightest)
	}
	if lowest := greysIn(t, dst, rectBox(lower)); lowest[len(lowest)/2] <= 0.9 {
		t.Errorf("lower bar's median %.2f, want the box erased (> 0.9)", lowest[len(lowest)/2])
	}
}

func TestRender_TextInLargePanelFallsBack(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	// A white panel inside a 3 px black frame holds a dark figure (enclosed
	// by the panel's light area) and two lines of text on the open panel.
	frame := image.Rect(40, 40, 760, 560)
	figure := image.Rect(500, 300, 600, 480)
	upper, lower := image.Rect(100, 222, 300, 246), image.Rect(100, 258, 300, 282)
	bars := []image.Rectangle{
		image.Rect(frame.Min.X, frame.Min.Y, frame.Max.X, frame.Min.Y+3),
		image.Rect(frame.Min.X, frame.Max.Y-3, frame.Max.X, frame.Max.Y),
		image.Rect(frame.Min.X, frame.Min.Y, frame.Min.X+3, frame.Max.Y),
		image.Rect(frame.Max.X-3, frame.Min.Y, frame.Max.X, frame.Max.Y),
		figure, upper, lower,
	}
	writeBalloonPNG(t, src, 800, 600, 255, nil, bars)
	letterLowerBar(t, src, dst, rectBox(lower))

	for name, r := range map[string]image.Rectangle{"upper bar": upper, "figure": figure} {
		greys := greysIn(t, dst, rectBox(r))
		if brightest := greys[len(greys)-1]; brightest >= 0.3 {
			t.Errorf("%s's brightest pixel %.2f, want it untouched (< 0.3)", name, brightest)
		}
	}
}

func TestRender_BalloonJoinedToPanelArtLeavesArtAlone(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	// A framed panel holds a balloon whose outline opens on its right into
	// the panel's light background, where a window frame (a long vertical
	// line) and a head (a filled circle) stand. The panel's light area is
	// within 16 padded boxes, but far wider than the lettering could reach.
	upper, lower := image.Rect(230, 222, 370, 246), image.Rect(230, 258, 370, 282)
	window := image.Rect(470, 165, 476, 355)
	bars := append(frameOf(image.Rect(140, 160, 540, 360)), window, upper, lower)
	writeBalloonPNG(t, src, 600, 500, 255, &balloonOval{300, 252, 110, 48, 3}, bars)
	head := func(x, y int) bool { dx, dy := x-505, y-230; return dx*dx+dy*dy <= 22*22 }
	gapped := readGray(t, src)
	for y := 0; y < 500; y++ {
		for x := 0; x < 600; x++ {
			switch {
			case head(x, y):
				gapped.Pix[y*gapped.Stride+x] = 0
			case x >= 395 && x < 415 && y >= 237 && y < 267: // the gap in the outline
				gapped.Pix[y*gapped.Stride+x] = 255
			}
		}
	}
	writeGray(t, src, gapped)
	letterLowerBar(t, src, dst, rectBox(lower))

	for name, r := range map[string]image.Rectangle{
		"window frame": window, "head": image.Rect(495, 220, 515, 240),
	} {
		greys := greysIn(t, dst, rectBox(r))
		if brightest := greys[len(greys)-1]; brightest >= 0.3 {
			t.Errorf("%s's brightest pixel %.2f, want it untouched (< 0.3)", name, brightest)
		}
	}
}

func TestRender_BigDarkShapeInsideBalloonKept(t *testing.T) {
	skipWithoutSwiftc(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	// A closed caption box holds two lines and a dark square three line
	// heights tall (LineHeight is 20).
	upper, lower := image.Rect(180, 210, 380, 232), image.Rect(180, 250, 420, 270)
	square := image.Rect(380, 280, 440, 340)
	bars := append(frameOf(image.Rect(140, 180, 460, 350)), square, lower)
	bars = append(bars, wordsOf(upper)...)
	writeBalloonPNG(t, src, 600, 500, 255, nil, bars)
	letterLowerBar(t, src, dst, rectBox(lower))

	if darkest := greysIn(t, dst, rectBox(upper))[0]; darkest <= 0.9 {
		t.Errorf("upper line's darkest pixel %.2f, want it erased (> 0.9)", darkest)
	}
	greys := greysIn(t, dst, rectBox(square.Inset(2)))
	if brightest := greys[len(greys)-1]; brightest >= 0.3 {
		t.Errorf("square's brightest pixel %.2f, want it kept (< 0.3)", brightest)
	}
}

func readGray(t *testing.T, path string) *image.Gray {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := img.(*image.Gray)
	if !ok {
		t.Fatalf("%s is not a grey PNG", path)
	}
	return g
}

func writeGray(t *testing.T, path string, img *image.Gray) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRender_BackingFillHugsLines(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	// A sign's edge stands 3 px outside the padded box (the box less 5 px),
	// where the text area's accent room reaches but two short lines,
	// centred, do not.
	box := image.Rect(200, 150, 400, 210)
	edge := image.Rect(box.Min.X-8, box.Min.Y-4, box.Min.X-5, box.Max.Y+4)
	writeBalloonPNG(t, src, 600, 400, 255, nil, []image.Rectangle{edge})
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: rectBox(box), LineHeight: 20, Text: "BI ĐÂY RỒI CẨN THẬN NHÉ"},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
	greys := greysIn(t, dst, rectBox(edge))
	if brightest := greys[len(greys)-1]; brightest >= 0.3 {
		t.Errorf("edge's brightest pixel %.2f, want it untouched (< 0.3)", brightest)
	}
}

func TestRender_BackingFillStillCoversDarkUnderText(t *testing.T) {
	tools := needTools(t)
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src.png"), filepath.Join(dir, "out.png")
	// A mid-grey page whose ring around the box reads 0.5 (a toned fill),
	// with white stripes from 4 px outside the padded box: overlong text
	// spills over them, and its backing must cover them.
	box := image.Rect(200, 200, 400, 220)
	padded := box.Inset(-5)
	img := image.NewGray(image.Rect(0, 0, 600, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 600; x++ {
			img.Pix[y*img.Stride+x] = 128
			if !image.Pt(x, y).In(padded.Inset(-4)) && y%2 == 0 {
				img.Pix[y*img.Stride+x] = 255
			}
		}
	}
	writeGray(t, src, img)
	text := strings.TrimSpace(strings.Repeat("CHỮ DÀI QUÁ ", 50))
	if _, err := tools.Letter(t.Context(), src, dst, []LetterBubble{
		{ID: "a", Box: rectBox(box), LineHeight: 20, Text: text},
	}); err != nil {
		t.Fatalf("Letter: %v", err)
	}
	// Rows above the padded box, beyond the ring, in the middle of the
	// lines: every pixel is fill or ink, none of the white stripes.
	above := [4]float64{270, float64(padded.Min.Y - 20), 60, 14}
	greys := greysIn(t, dst, above)
	if brightest := greys[len(greys)-1]; brightest >= 0.6 {
		t.Errorf("brightest pixel above the box %.2f, want the stripes covered (< 0.6)", brightest)
	}
	if median := greys[len(greys)/2]; median < 0.4 || median > 0.6 {
		t.Errorf("median above the box %.2f, want the 0.5 fill", median)
	}
}
