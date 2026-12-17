package pdfpages

import (
	"reflect"
	"testing"
)

const sampleList = `page   num  type   width height color comp bpc  enc interp  object ID x-ppi y-ppi size ratio
--------------------------------------------------------------------------------------------
   1     0 image      64    64  rgb     3   8  jpeg   no         3  0    64    64  968B 7.9%
   2     1 image      30    30  rgb     3   8  jpeg   no         6  0    60    30  725B  27%
   2     2 image      30    30  rgb     3   8  jpeg   no         7  0    60    30  726B  27%
   4     4 image      40    40  rgb     3   8  jpeg   no        14  0    40    40  946B  20%
   4     5 smask      20    20  gray    1   8  image  no        14  0    20    20  285B  71%
`

func TestParseList(t *testing.T) {
	rows, err := parseList([]byte(sampleList))
	if err != nil {
		t.Fatal(err)
	}
	want := []listRow{
		{Page: 1, Num: 0, Type: "image", Width: 64, Height: 64, Color: "rgb", Comp: 3, Enc: "jpeg", XPPI: 64, YPPI: 64},
		{Page: 2, Num: 1, Type: "image", Width: 30, Height: 30, Color: "rgb", Comp: 3, Enc: "jpeg", XPPI: 60, YPPI: 30},
		{Page: 2, Num: 2, Type: "image", Width: 30, Height: 30, Color: "rgb", Comp: 3, Enc: "jpeg", XPPI: 60, YPPI: 30},
		{Page: 4, Num: 4, Type: "image", Width: 40, Height: 40, Color: "rgb", Comp: 3, Enc: "jpeg", XPPI: 40, YPPI: 40},
		{Page: 4, Num: 5, Type: "smask", Width: 20, Height: 20, Color: "gray", Comp: 1, Enc: "image", XPPI: 20, YPPI: 20},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows:\n got %+v\nwant %+v", rows, want)
	}
}

func TestParseListRejectsMalformedRow(t *testing.T) {
	bad := sampleList + "   x     6 image  oops\n"
	if _, err := parseList([]byte(bad)); err == nil {
		t.Fatal("want an error for a malformed row")
	}
}

func TestParseInfo(t *testing.T) {
	out := `Tagged:          no
Pages:           3
Encrypted:       no
Page    1 size:  595.276 x 841.89 pts (A4)
Page    1 rot:   0
Page    2 size:  72 x 72 pts
Page    2 rot:   90
Page    3 size:  36 x 72 pts
Page    3 rot:   0
File size:       10272 bytes
`
	pages, err := parseInfo([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	want := []pageInfo{{W: 595.276, H: 841.89}, {W: 72, H: 72, Rot: 90}, {W: 36, H: 72}}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("pages: got %+v, want %+v", pages, want)
	}
}

func TestParseInfoMissingPageLines(t *testing.T) {
	out := "Pages:           2\nPage    1 size:  72 x 72 pts\nPage    1 rot:   0\n"
	if _, err := parseInfo([]byte(out)); err == nil {
		t.Fatal("want an error when a page has no size line")
	}
}

func TestParseText(t *testing.T) {
	got := parseText([]byte("\f  \n\fHi\n\f\f"), 4)
	want := []bool{false, false, true, false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCopyable(t *testing.T) {
	page := pageInfo{W: 72, H: 72}
	jpegRow := listRow{Page: 1, Type: "image", Width: 64, Height: 64, Color: "rgb", Comp: 3, Enc: "jpeg", XPPI: 64, YPPI: 64}
	with := func(f func(*listRow)) listRow { r := jpegRow; f(&r); return r }

	cases := []struct {
		name    string
		page    pageInfo
		rows    []listRow
		text    bool
		wantExt string
	}{
		{"rgb jpeg", page, []listRow{jpegRow}, false, "jpg"},
		{"gray jpeg", page, []listRow{with(func(r *listRow) { r.Color, r.Comp = "gray", 1 })}, false, "jpg"},
		{"icc rgb jpeg", page, []listRow{with(func(r *listRow) { r.Color = "icc" })}, false, "jpg"},
		{"rgb flate", page, []listRow{with(func(r *listRow) { r.Enc = "image" })}, false, "png"},
		{"no image", page, nil, false, ""},
		{"two images", page, []listRow{jpegRow, jpegRow}, false, ""},
		{"smask", page, []listRow{jpegRow, with(func(r *listRow) { r.Type = "smask" })}, false, ""},
		{"stencil only", page, []listRow{with(func(r *listRow) { r.Type = "stencil" })}, false, ""},
		{"cmyk jpeg", page, []listRow{with(func(r *listRow) { r.Color, r.Comp = "cmyk", 4 })}, false, ""},
		{"icc cmyk", page, []listRow{with(func(r *listRow) { r.Color, r.Comp = "icc", 4 })}, false, ""},
		{"indexed", page, []listRow{with(func(r *listRow) { r.Color, r.Enc = "index", "image" })}, false, ""},
		{"jp2", page, []listRow{with(func(r *listRow) { r.Enc = "jpx" })}, false, ""},
		{"jbig2", page, []listRow{with(func(r *listRow) { r.Enc = "jbig2" })}, false, ""},
		{"ccitt", page, []listRow{with(func(r *listRow) { r.Enc = "ccitt" })}, false, ""},
		{"rotated page", pageInfo{W: 72, H: 72, Rot: 90}, []listRow{jpegRow}, false, ""},
		{"partial cover", page, []listRow{with(func(r *listRow) { r.XPPI, r.YPPI = 128, 128 })}, false, ""},
		{"near-full cover", page, []listRow{with(func(r *listRow) { r.XPPI, r.YPPI = 65, 63 })}, false, "jpg"},
		{"text on page", page, []listRow{jpegRow}, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ext, ok := copyable(c.page, c.rows, c.text)
			if ext != c.wantExt || ok != (c.wantExt != "") {
				t.Fatalf("copyable = %q, %v; want %q", ext, ok, c.wantExt)
			}
		})
	}
}
