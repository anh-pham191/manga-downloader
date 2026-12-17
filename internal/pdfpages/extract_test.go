package pdfpages

import (
	"bytes"
	"context"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func requirePoppler(t *testing.T) {
	t.Helper()
	if err := CheckTools(); err != nil {
		t.Skipf("poppler not installed: %v", err)
	}
}

// recordTools records each tool run (base name plus first argument) for
// the rest of the test.
func recordTools(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	orig := runTool
	runTool = func(ctx context.Context, bin string, args ...string) ([]byte, error) {
		calls = append(calls, filepath.Base(bin)+" "+strings.Join(args[:1], ""))
		return orig(ctx, bin, args...)
	}
	t.Cleanup(func() { runTool = orig })
	return &calls
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func imageSize(t *testing.T, path string) (int, int) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return cfg.Width, cfg.Height
}

func TestCheckTools(t *testing.T) {
	requirePoppler(t)
	if err := CheckTools(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractSingleImagePagesKeepsOriginalJPEGs(t *testing.T) {
	requirePoppler(t)
	p1, p2 := jpegImage(t, 64, 64, 1), jpegImage(t, 48, 96, 2)
	pdf := buildPDF(t, []testPage{
		{W: 72, H: 72, Images: []testImage{p1}},
		{W: 36, H: 72, Images: []testImage{p2}},
	})
	dest := filepath.Join(t.TempDir(), "chap-0001")
	calls := recordTools(t)

	n, err := Extract(context.Background(), pdf, dest, 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("pages = %d, want 2", n)
	}
	if got, want := dirNames(t, dest), []string{"001.jpg", "002.jpg"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	for name, im := range map[string]testImage{"001.jpg": p1, "002.jpg": p2} {
		b, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, im.Data) {
			t.Errorf("%s is not byte-identical to the embedded JPEG", name)
		}
	}
	extracts := 0
	for _, c := range *calls {
		if strings.HasPrefix(c, "pdftoppm") {
			t.Errorf("rendered a page although every page is one image: %v", *calls)
		}
		if c == "pdfimages -all" {
			extracts++
		}
	}
	if extracts != 1 {
		t.Errorf("pdfimages -all ran %d times, want once in bulk: %v", extracts, *calls)
	}
}

func TestExtractNamesFromFirstIndex(t *testing.T) {
	requirePoppler(t)
	pdf := buildPDF(t, []testPage{
		{W: 72, H: 72, Images: []testImage{jpegImage(t, 64, 64, 1)}},
		{W: 72, H: 72, Images: []testImage{jpegImage(t, 64, 64, 2)}},
	})
	dest := t.TempDir()
	if _, err := Extract(context.Background(), pdf, dest, 7); err != nil {
		t.Fatal(err)
	}
	if got, want := dirNames(t, dest), []string{"007.jpg", "008.jpg"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestExtractRendersPageWithTwoImages(t *testing.T) {
	requirePoppler(t)
	left, right := jpegImage(t, 30, 30, 1), jpegImage(t, 30, 30, 2)
	left.PW, left.PH = 36, 72
	right.X, right.PW, right.PH = 36, 36, 72
	first := jpegImage(t, 64, 64, 3)
	pdf := buildPDF(t, []testPage{
		{W: 72, H: 72, Images: []testImage{first}},
		{W: 72, H: 72, Images: []testImage{left, right}},
	})
	dest := t.TempDir()
	n, err := Extract(context.Background(), pdf, dest, 1)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("pages = %d, want 2", n)
	}
	if got, want := dirNames(t, dest), []string{"001.jpg", "002.png"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	b, _ := os.ReadFile(filepath.Join(dest, "001.jpg"))
	if !bytes.Equal(b, first.Data) {
		t.Error("001.jpg is not byte-identical to the embedded JPEG")
	}
	// A 72 pt page rendered at 150 dpi is 150 px square.
	if w, h := imageSize(t, filepath.Join(dest, "002.png")); w != 150 || h != 150 {
		t.Errorf("002.png is %dx%d, want a 150x150 render", w, h)
	}
}

// Pages pdfimages cannot hand over as a faithful JPEG or PNG are rendered,
// and the extraction leaves no side files (.tif, mask PNGs) in destDir.
func TestExtractRendersUnsafePages(t *testing.T) {
	requirePoppler(t)
	gray := flateImage(t, 20, 20, 1, "DeviceGray")
	masked := jpegImage(t, 40, 40, 3)
	masked.SMask = &gray
	partial := jpegImage(t, 30, 30, 4)
	partial.PW, partial.PH = 36, 36

	cases := map[string]testPage{
		"cmyk":    {W: 72, H: 72, Images: []testImage{flateImage(t, 10, 10, 4, "DeviceCMYK")}},
		"smask":   {W: 72, H: 72, Images: []testImage{masked}},
		"rotated": {W: 72, H: 72, Rotate: 90, Images: []testImage{jpegImage(t, 64, 64, 5)}},
		"partial": {W: 72, H: 72, Images: []testImage{partial}},
		"text":    {W: 72, H: 72, Text: "Hi", Images: []testImage{jpegImage(t, 64, 64, 6)}},
		"blank":   {W: 72, H: 72},
	}
	for name, page := range cases {
		t.Run(name, func(t *testing.T) {
			pdf := buildPDF(t, []testPage{page})
			dest := t.TempDir()
			if _, err := Extract(context.Background(), pdf, dest, 1); err != nil {
				t.Fatal(err)
			}
			if got, want := dirNames(t, dest), []string{"001.png"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("files = %v, want %v", got, want)
			}
			if w, h := imageSize(t, filepath.Join(dest, "001.png")); w != 150 || h != 150 {
				t.Errorf("001.png is %dx%d, want a 150x150 render", w, h)
			}
		})
	}
}

func TestExtractCopiesFlateImageAsPNG(t *testing.T) {
	requirePoppler(t)
	pdf := buildPDF(t, []testPage{{W: 72, H: 72, Images: []testImage{flateImage(t, 10, 10, 3, "DeviceRGB")}}})
	dest := t.TempDir()
	if _, err := Extract(context.Background(), pdf, dest, 1); err != nil {
		t.Fatal(err)
	}
	if got, want := dirNames(t, dest), []string{"001.png"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	// The image's own 10x10 pixels, not a 150x150 render.
	if w, h := imageSize(t, filepath.Join(dest, "001.png")); w != 10 || h != 10 {
		t.Errorf("001.png is %dx%d, want the 10x10 original", w, h)
	}
}

func TestExtractRendersJP2Page(t *testing.T) {
	requirePoppler(t)
	opj, err := exec.LookPath("opj_compress")
	if err != nil {
		t.Skip("opj_compress not installed")
	}
	dir := t.TempDir()
	src, jp2 := filepath.Join(dir, "in.png"), filepath.Join(dir, "out.jp2")
	var b bytes.Buffer
	if err := png.Encode(&b, gradient(32, 32, 1)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(opj, "-i", src, "-o", jp2).CombinedOutput(); err != nil {
		t.Skipf("opj_compress failed: %v %s", err, out)
	}
	data, err := os.ReadFile(jp2)
	if err != nil {
		t.Fatal(err)
	}
	pdf := buildPDF(t, []testPage{{W: 72, H: 72, Images: []testImage{{W: 32, H: 32, Filter: "JPXDecode", Color: "DeviceRGB", Data: data}}}})
	dest := t.TempDir()
	if _, err := Extract(context.Background(), pdf, dest, 1); err != nil {
		t.Fatal(err)
	}
	if got, want := dirNames(t, dest), []string{"001.png"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if w, h := imageSize(t, filepath.Join(dest, "001.png")); w != 150 || h != 150 {
		t.Errorf("001.png is %dx%d, want a 150x150 render", w, h)
	}
}

func TestExtractCorruptPDF(t *testing.T) {
	requirePoppler(t)
	pdf := filepath.Join(t.TempDir(), "bad.pdf")
	if err := os.WriteFile(pdf, []byte("<html>not a pdf</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if _, err := Extract(context.Background(), pdf, dest, 1); err == nil {
		t.Fatal("want an error for a corrupt PDF")
	}
	if names := dirNames(t, dest); len(names) != 0 {
		t.Fatalf("destDir holds %v after a failure", names)
	}
}

func TestExtractZeroPages(t *testing.T) {
	requirePoppler(t)
	pdf := buildPDF(t, nil)
	if _, err := Extract(context.Background(), pdf, t.TempDir(), 1); err == nil {
		t.Fatal("want an error for a PDF with no pages")
	}
}

func TestExtractCancelled(t *testing.T) {
	requirePoppler(t)
	pdf := buildPDF(t, []testPage{{W: 72, H: 72, Images: []testImage{jpegImage(t, 64, 64, 1)}}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dest := t.TempDir()
	if _, err := Extract(ctx, pdf, dest, 1); err == nil {
		t.Fatal("want an error for a cancelled context")
	}
	if names := dirNames(t, dest); len(names) != 0 {
		t.Fatalf("destDir holds %v after a failure", names)
	}
}
