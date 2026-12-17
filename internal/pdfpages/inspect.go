package pdfpages

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// listRow is one row of `pdfimages -list`: one image drawn on a page.
type listRow struct {
	Page, Num     int
	Type          string // image, mask, smask or stencil
	Width, Height int
	Color         string // gray, rgb, cmyk, icc, index, ...
	Comp          int
	Enc           string // image (raw/flate), jpeg, jpx, jbig2, ccitt
	XPPI, YPPI    float64
}

// parseList reads `pdfimages -list` output. Columns: page num type width
// height color comp bpc enc interp object ID x-ppi y-ppi size ratio.
func parseList(out []byte) ([]listRow, error) {
	var rows []listRow
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || f[0] == "page" || strings.HasPrefix(f[0], "---") {
			continue
		}
		if len(f) < 14 {
			return nil, fmt.Errorf("pdfimages -list: short row %q", sc.Text())
		}
		var r listRow
		var err error
		ints := []struct {
			dst *int
			s   string
		}{{&r.Page, f[0]}, {&r.Num, f[1]}, {&r.Width, f[3]}, {&r.Height, f[4]}, {&r.Comp, f[6]}}
		for _, v := range ints {
			if *v.dst, err = strconv.Atoi(v.s); err != nil {
				return nil, fmt.Errorf("pdfimages -list: row %q: %w", sc.Text(), err)
			}
		}
		if r.XPPI, err = strconv.ParseFloat(f[12], 64); err != nil {
			return nil, fmt.Errorf("pdfimages -list: row %q: %w", sc.Text(), err)
		}
		if r.YPPI, err = strconv.ParseFloat(f[13], 64); err != nil {
			return nil, fmt.Errorf("pdfimages -list: row %q: %w", sc.Text(), err)
		}
		r.Type, r.Color, r.Enc = f[2], f[5], f[8]
		rows = append(rows, r)
	}
	return rows, sc.Err()
}

// pageInfo is one page as pdfinfo reports it: the crop box size in
// points and the /Rotate value.
type pageInfo struct {
	W, H float64
	Rot  int
}

var (
	pagesLine = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)
	sizeLine  = regexp.MustCompile(`(?m)^Page\s+(\d+)\s+size:\s+([0-9.]+) x ([0-9.]+) pts`)
	rotLine   = regexp.MustCompile(`(?m)^Page\s+(\d+)\s+rot:\s+(-?\d+)\s*$`)
)

// parseInfo reads `pdfinfo -f 1 -l <big>` output into one pageInfo per
// page. A page with no size line is an error.
func parseInfo(out []byte) ([]pageInfo, error) {
	m := pagesLine.FindSubmatch(out)
	if m == nil {
		return nil, fmt.Errorf("pdfinfo: no page count")
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return nil, fmt.Errorf("pdfinfo: page count: %w", err)
	}
	pages := make([]pageInfo, n)
	seen := make([]bool, n)
	for _, m := range sizeLine.FindAllSubmatch(out, -1) {
		i, _ := strconv.Atoi(string(m[1]))
		if i < 1 || i > n {
			continue
		}
		w, errW := strconv.ParseFloat(string(m[2]), 64)
		h, errH := strconv.ParseFloat(string(m[3]), 64)
		if errW != nil || errH != nil {
			return nil, fmt.Errorf("pdfinfo: page %d size %q x %q", i, m[2], m[3])
		}
		pages[i-1].W, pages[i-1].H, seen[i-1] = w, h, true
	}
	for _, m := range rotLine.FindAllSubmatch(out, -1) {
		i, _ := strconv.Atoi(string(m[1]))
		if i >= 1 && i <= n {
			pages[i-1].Rot, _ = strconv.Atoi(string(m[2]))
		}
	}
	for i, ok := range seen {
		if !ok {
			return nil, fmt.Errorf("pdfinfo: no size for page %d", i+1)
		}
	}
	return pages, nil
}

// parseText reads `pdftotext` output, where a form feed ends each page,
// and reports which of the first n pages hold any text.
func parseText(out []byte, n int) []bool {
	has := make([]bool, n)
	for i, page := range bytes.Split(out, []byte{'\f'}) {
		if i >= n {
			break
		}
		has[i] = len(bytes.TrimSpace(page)) > 0
	}
	return has
}

// coverTolerance is how far an image's drawn size may differ from the
// page's and still count as the whole page. pdfimages rounds its ppi to
// whole numbers, so an exact match cannot be required.
const coverTolerance = 0.03

// copyable reports whether pdfimages hands over a page exactly as it
// looks, and the extension pdfimages -all writes for it. That holds
// only for an unrotated page with no text whose one image row is a
// gray or RGB JPEG or raw/Flate image covering the whole page, with no
// mask. Everything else is rendered.
func copyable(page pageInfo, rows []listRow, hasText bool) (string, bool) {
	if page.Rot%360 != 0 || hasText || len(rows) != 1 {
		return "", false
	}
	r := rows[0]
	if r.Type != "image" {
		return "", false
	}
	switch {
	case r.Color == "gray" || r.Color == "rgb":
	case r.Color == "icc" && (r.Comp == 1 || r.Comp == 3):
	default:
		return "", false
	}
	var ext string
	switch r.Enc {
	case "jpeg":
		ext = "jpg"
	case "image":
		ext = "png"
	default:
		return "", false
	}
	if r.XPPI <= 0 || r.YPPI <= 0 || page.W <= 0 || page.H <= 0 {
		return "", false
	}
	drawnW, drawnH := float64(r.Width)/r.XPPI*72, float64(r.Height)/r.YPPI*72
	if math.Abs(drawnW-page.W) > coverTolerance*page.W || math.Abs(drawnH-page.H) > coverTolerance*page.H {
		return "", false
	}
	return ext, true
}
