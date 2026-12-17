package pdfpages

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testImage is one image XObject on a test page.
type testImage struct {
	W, H   int
	Filter string // "DCTDecode" or "FlateDecode"
	Color  string // "DeviceRGB", "DeviceGray" or "DeviceCMYK"
	Data   []byte // the stream bytes as stored
	SMask  *testImage
	// Placement in points: x, y, width, height. A zero width covers the page.
	X, Y, PW, PH float64
}

// testPage is one page of a test PDF.
type testPage struct {
	W, H   float64 // MediaBox in points
	Rotate int
	Images []testImage
	Text   string // drawn in Helvetica when set
}

// buildPDF writes a minimal PDF holding the given pages and returns its
// path. Every image is drawn with a plain scale-and-translate matrix.
func buildPDF(t *testing.T, pages []testPage) string {
	t.Helper()
	var objs []string // objs[i] is object i+1's body
	add := func(body string) int {
		objs = append(objs, body)
		return len(objs)
	}
	reserve := func() int { return add("") }

	catalog := reserve()
	pagesObj := reserve()
	var kids []string
	for _, p := range pages {
		var xobjs, content strings.Builder
		for i, im := range p.Images {
			id := addImage(add, im)
			name := fmt.Sprintf("Im%d", i)
			fmt.Fprintf(&xobjs, "/%s %d 0 R ", name, id)
			pw, ph, x, y := im.PW, im.PH, im.X, im.Y
			if pw == 0 {
				pw, ph, x, y = p.W, p.H, 0, 0
			}
			fmt.Fprintf(&content, "q %g 0 0 %g %g %g cm /%s Do Q\n", pw, ph, x, y, name)
		}
		font := ""
		if p.Text != "" {
			fmt.Fprintf(&content, "BT /F1 12 Tf 10 10 Td (%s) Tj ET\n", p.Text)
			font = "/Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> "
		}
		cs := content.String()
		contents := add(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(cs), cs))
		page := add(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %g %g] /Rotate %d /Resources << %s/XObject << %s>> >> /Contents %d 0 R >>",
			pagesObj, p.W, p.H, p.Rotate, font, xobjs.String(), contents))
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
	}
	objs[catalog-1] = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj)
	objs[pagesObj-1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(objs))
	for i, body := range objs {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, catalog, xref)

	path := filepath.Join(t.TempDir(), "test.pdf")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func addImage(add func(string) int, im testImage) int {
	smask := ""
	if im.SMask != nil {
		smask = fmt.Sprintf("/SMask %d 0 R ", addImage(add, *im.SMask))
	}
	// Stream bytes go through a string unchanged; Go strings hold any bytes.
	return add(fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent 8 /Filter /%s %s/Length %d >>\nstream\n%s\nendstream",
		im.W, im.H, im.Color, im.Filter, smask, len(im.Data), string(im.Data)))
}

// gradient is a synthetic test picture whose pixels vary with seed.
func gradient(w, h, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x*255/w + seed), uint8(y*255/h + seed*3), uint8(seed * 40), 255})
		}
	}
	return img
}

func jpegBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// jpegImage is a full-page RGB DCT image of w x h pixels.
func jpegImage(t *testing.T, w, h, seed int) testImage {
	return testImage{W: w, H: h, Filter: "DCTDecode", Color: "DeviceRGB", Data: jpegBytes(t, gradient(w, h, seed))}
}

// flateImage is a full-page Flate image with comps channels per pixel.
func flateImage(t *testing.T, w, h, comps int, colour string) testImage {
	t.Helper()
	raw := make([]byte, w*h*comps)
	for i := range raw {
		raw[i] = byte(i * 7)
	}
	var b bytes.Buffer
	zw := zlib.NewWriter(&b)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return testImage{W: w, H: h, Filter: "FlateDecode", Color: colour, Data: b.Bytes()}
}
