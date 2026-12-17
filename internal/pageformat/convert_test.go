package pageformat

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func testImage(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 8), 90, 255})
		}
	}
	return m
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, testImage(24, 24), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, testImage(24, 24)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// offsetGIF has a 20x10 logical screen whose first frame covers only a
// 4x4 patch at (5,2), so a correct conversion keeps the full canvas.
func offsetGIF(t *testing.T) []byte {
	t.Helper()
	first := image.NewPaletted(image.Rect(5, 2, 9, 6), palette.Plan9)
	second := image.NewPaletted(image.Rect(0, 0, 20, 10), palette.Plan9)
	for i := range first.Pix {
		first.Pix[i] = 1
	}
	g := &gif.GIF{
		Image:  []*image.Paletted{first, second},
		Delay:  []int{10, 10},
		Config: image.Config{ColorModel: color.Palette(palette.Plan9), Width: 20, Height: 10},
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func avifBytes(t *testing.T, bin string) []byte {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "in.png")
	out := filepath.Join(dir, "out.avif")
	writeFile(t, in, pngBytes(t))
	if b, err := exec.Command(bin, "-q", "50", in, out).CombinedOutput(); err != nil {
		t.Fatalf("avifenc: %v\n%s", err, b)
	}
	return readFile(t, out)
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	return readFile(t, filepath.Join("testdata", name))
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func assertNames(t *testing.T, dir string, want []string) {
	t.Helper()
	sort.Strings(want)
	got := dirNames(t, dir)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("dir holds %v, want %v", got, want)
	}
}

func assertAVIF(t *testing.T, path string) {
	t.Helper()
	if f := Sniff(readFile(t, path)); f != AVIF {
		t.Fatalf("%s sniffs as %v, want AVIF", filepath.Base(path), f)
	}
}

// decodedSize decodes an AVIF with avifdec and returns its pixel size.
func decodedSize(t *testing.T, path string) (int, int) {
	t.Helper()
	bin, err := exec.LookPath("avifdec")
	if err != nil {
		t.Skip("avifdec not installed")
	}
	out := filepath.Join(t.TempDir(), "decoded.png")
	if b, err := exec.Command(bin, path, out).CombinedOutput(); err != nil {
		t.Fatalf("avifdec %s: %v\n%s", path, err, b)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Width, cfg.Height
}

func TestConvertDir_EveryPageLeavesAsAVIF(t *testing.T) {
	bin := skipWithoutEncoder(t)
	dir := t.TempDir()
	existing := avifBytes(t, bin)

	writeFile(t, filepath.Join(dir, "001.jpg"), jpegBytes(t))
	writeFile(t, filepath.Join(dir, "002.png"), pngBytes(t))
	writeFile(t, filepath.Join(dir, "003.jpg"), fixture(t, "tiny.webp")) // WebP under .jpg
	writeFile(t, filepath.Join(dir, "004.gif"), offsetGIF(t))
	writeFile(t, filepath.Join(dir, "005.avif"), existing)
	writeFile(t, filepath.Join(dir, "006.bin"), jpegBytes(t))  // odd extension from a URL
	writeFile(t, filepath.Join(dir, "007.avif"), jpegBytes(t)) // JPEG under .avif
	writeFile(t, filepath.Join(dir, "008.JPG"), jpegBytes(t))
	writeFile(t, filepath.Join(dir, "zzz-comments.png"), pngBytes(t))
	writeFile(t, filepath.Join(dir, ".ok"), []byte("ok"))
	writeFile(t, filepath.Join(dir, ".hidden"), []byte("dot"))

	skipped, err := ConvertDir(context.Background(), dir)
	if err != nil {
		t.Fatalf("ConvertDir: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none", skipped)
	}

	pages := []string{"001.avif", "002.avif", "003.avif", "004.avif", "005.avif",
		"006.avif", "007.avif", "008.avif", "zzz-comments.avif"}
	assertNames(t, dir, append([]string{".hidden", ".ok"}, pages...))
	for _, p := range pages {
		assertAVIF(t, filepath.Join(dir, p))
	}
	if !bytes.Equal(readFile(t, filepath.Join(dir, "005.avif")), existing) {
		t.Fatal("an existing AVIF page was re-encoded")
	}
	if string(readFile(t, filepath.Join(dir, ".ok"))) != "ok" ||
		string(readFile(t, filepath.Join(dir, ".hidden"))) != "dot" {
		t.Fatal("non-page files were changed")
	}
	if w, h := decodedSize(t, filepath.Join(dir, "004.avif")); w != 20 || h != 10 {
		t.Fatalf("GIF page decoded to %dx%d, want the 20x10 logical screen", w, h)
	}
}

func TestConvertDir_UnreadablePagesBecomeNotices(t *testing.T) {
	skipWithoutEncoder(t)
	dir := t.TempDir()
	good := jpegBytes(t)

	writeFile(t, filepath.Join(dir, "001.jpg"), good)
	writeFile(t, filepath.Join(dir, "002.jpg"), good[:len(good)/2]) // truncated
	writeFile(t, filepath.Join(dir, "003.jpg"), []byte("<!DOCTYPE html><html><body>404</body></html>"))
	writeFile(t, filepath.Join(dir, "004.webp"), fixture(t, "animated.webp"))
	writeFile(t, filepath.Join(dir, "005.png"), nil)

	skipped, err := ConvertDir(context.Background(), dir)
	if err != nil {
		t.Fatalf("ConvertDir: %v", err)
	}
	var names []string
	for _, s := range skipped {
		if s.Err == nil {
			t.Errorf("skipped page %s has no reason", s.Name)
		}
		names = append(names, s.Name)
	}
	if got := strings.Join(names, ","); got != "002.jpg,003.jpg,004.webp,005.png" {
		t.Fatalf("skipped = %s", got)
	}

	pages := []string{"001.avif", "002.avif", "003.avif", "004.avif", "005.avif"}
	assertNames(t, dir, pages)
	for _, p := range pages {
		assertAVIF(t, filepath.Join(dir, p))
	}
}

func TestConvertDir_IsIdempotent(t *testing.T) {
	skipWithoutEncoder(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "001.png"), pngBytes(t))
	if _, err := ConvertDir(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	first := readFile(t, filepath.Join(dir, "001.avif"))
	if _, err := ConvertDir(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, readFile(t, filepath.Join(dir, "001.avif"))) {
		t.Fatal("second pass changed an AVIF page")
	}
	assertNames(t, dir, []string{"001.avif"})
}

func TestConvertDir_CancelledContextFails(t *testing.T) {
	skipWithoutEncoder(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "001.png"), pngBytes(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ConvertDir(ctx, dir)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	for _, n := range dirNames(t, dir) {
		if strings.HasSuffix(n, ".part") {
			t.Fatalf("left a partial file %s", n)
		}
	}
}

func TestConvertDir_MissingDirFails(t *testing.T) {
	skipWithoutEncoder(t)
	if _, err := ConvertDir(context.Background(), filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("want an error for a missing directory")
	}
}

// rejectingEncoder is a stand-in avifenc that refuses every input, as
// the real one does with an image it cannot handle.
func rejectingEncoder(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "avifenc")
	writeFile(t, bin, []byte("#!/bin/sh\necho 'cannot encode this image' >&2\nexit 1\n"))
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestConvertDir_EncoderRejectionKeepsOriginal(t *testing.T) {
	dir := t.TempDir()
	original := jpegBytes(t)
	writeFile(t, filepath.Join(dir, "001.jpg"), original)
	writeFile(t, filepath.Join(dir, "002.jpg"), fixture(t, "tiny.webp"))

	skipped, err := convertDir(context.Background(), rejectingEncoder(t), dir)
	if err != nil {
		t.Fatalf("convertDir: %v", err)
	}
	if len(skipped) != 2 {
		t.Fatalf("skipped = %v, want both pages", skipped)
	}
	for _, s := range skipped {
		if !s.Kept {
			t.Errorf("%s: Kept = false, want the original kept", s.Name)
		}
		if s.Err == nil || !strings.Contains(s.Err.Error(), "could not be encoded") {
			t.Errorf("%s: cause = %v, want it to say the page could not be encoded", s.Name, s.Err)
		}
	}
	assertNames(t, dir, []string{"001.jpg", "002.jpg"})
	if !bytes.Equal(readFile(t, filepath.Join(dir, "001.jpg")), original) {
		t.Fatal("the original page bytes were changed")
	}
}

func TestConvertDir_StemCollisionFails(t *testing.T) {
	bin := skipWithoutEncoder(t)
	cases := map[string][]struct {
		name string
		data []byte
	}{
		"two sources":     {{"001.jpg", jpegBytes(t)}, {"001.PNG", pngBytes(t)}},
		"source and AVIF": {{"005.jpg", jpegBytes(t)}, {"005.avif", avifBytes(t, bin)}},
	}
	for label, files := range cases {
		t.Run(label, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range files {
				writeFile(t, filepath.Join(dir, f.name), f.data)
			}
			_, err := ConvertDir(context.Background(), dir)
			stem := strings.TrimSuffix(files[0].name, filepath.Ext(files[0].name))
			if err == nil || !strings.Contains(err.Error(), stem) {
				t.Fatalf("err = %v, want an error naming stem %s", err, stem)
			}
			for _, f := range files {
				if !bytes.Equal(readFile(t, filepath.Join(dir, f.name)), f.data) {
					t.Fatalf("%s was changed", f.name)
				}
			}
		})
	}
}

func TestConvertDir_AVIFPagesNeedNoSlot(t *testing.T) {
	bin := skipWithoutEncoder(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "001.avif"), avifBytes(t, bin))
	writeFile(t, filepath.Join(dir, "002.jpg"), avifBytes(t, bin)) // AVIF under .jpg
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ConvertDir(ctx, dir); err != nil {
		t.Fatalf("ConvertDir on AVIF pages with a cancelled context: %v", err)
	}
	assertNames(t, dir, []string{"001.avif", "002.avif"})
}

// A stem clash is a content problem with the folder, not a filesystem
// failure: callers tell the two apart with ErrStemClash.
func TestConvertDir_StemClashIsErrStemClash(t *testing.T) {
	skipWithoutEncoder(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "001.jpg"), jpegBytes(t))
	writeFile(t, filepath.Join(dir, "001.png"), pngBytes(t))
	if _, err := ConvertDir(context.Background(), dir); !errors.Is(err, ErrStemClash) {
		t.Fatalf("err = %v, want ErrStemClash", err)
	}
}
