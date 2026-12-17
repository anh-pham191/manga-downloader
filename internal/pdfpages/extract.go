package pdfpages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/anhpham/downloader/internal/layout"
)

// renderDPI is the resolution of pages pdfimages cannot copy.
const renderDPI = 150

var (
	// imagesName matches `pdfimages -all -p` output: <root>-<page>-<num>.<ext>.
	imagesName = regexp.MustCompile(`^img-(\d+)-(\d+)\.([a-z0-9]+)$`)
	// renderName matches pdftoppm output, whose page number is padded to
	// the document's page-count width: <root>-<page>.png.
	renderName = regexp.MustCompile(`^r-(\d+)\.png$`)
)

// Extract writes every page of pdfPath into destDir as
// layout.ImageName(firstIndex+i, ext), in page order, and returns the
// page count. A page that is exactly one full-page gray or RGB JPEG or
// PNG-able image keeps its original bytes (one bulk pdfimages call for
// all such pages); every other page is rendered to PNG with pdftoppm.
// All work happens in a private temp dir, and destDir receives only the
// final page files, none of them on failure. Zero pages is an error.
func Extract(ctx context.Context, pdfPath, destDir string, firstIndex int) (int, error) {
	bins, err := tools()
	if err != nil {
		return 0, err
	}
	infoOut, err := runTool(ctx, bins["pdfinfo"], "-f", "1", "-l", strconv.Itoa(math.MaxInt32), pdfPath)
	if err != nil {
		return 0, err
	}
	pages, err := parseInfo(infoOut)
	if err != nil {
		return 0, err
	}
	if len(pages) == 0 {
		return 0, errors.New("pdf has no pages")
	}
	listOut, err := runTool(ctx, bins["pdfimages"], "-list", pdfPath)
	if err != nil {
		return 0, err
	}
	rows, err := parseList(listOut)
	if err != nil {
		return 0, err
	}
	textOut, err := runTool(ctx, bins["pdftotext"], pdfPath, "-")
	if err != nil {
		return 0, err
	}
	hasText := parseText(textOut, len(pages))
	byPage := make(map[int][]listRow)
	for _, r := range rows {
		byPage[r.Page] = append(byPage[r.Page], r)
	}

	tmp, err := os.MkdirTemp("", "pdfpages-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmp)

	// files[i] is page i+1's finished image inside tmp.
	files := make([]string, len(pages))
	if err := copyImages(ctx, bins["pdfimages"], pdfPath, tmp, pages, byPage, hasText, files); err != nil {
		return 0, err
	}
	if err := renderRest(ctx, bins["pdftoppm"], pdfPath, tmp, files); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := placePages(files, destDir, firstIndex); err != nil {
		return 0, err
	}
	return len(pages), nil
}

// copyImages runs one `pdfimages -all` over the document when any page
// is copyable and fills files for those pages. A page whose output is
// missing or has an unexpected extension is left for rendering.
func copyImages(ctx context.Context, bin, pdfPath, tmp string, pages []pageInfo, byPage map[int][]listRow, hasText []bool, files []string) error {
	want := make(map[[2]int]string) // (page, image num) -> expected extension
	for i, p := range pages {
		if ext, ok := copyable(p, byPage[i+1], hasText[i]); ok {
			want[[2]int{i + 1, byPage[i+1][0].Num}] = ext
		}
	}
	if len(want) == 0 {
		return nil
	}
	dir := filepath.Join(tmp, "images")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if _, err := runTool(ctx, bin, "-all", "-p", pdfPath, filepath.Join(dir, "img")); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		m := imagesName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		page, _ := strconv.Atoi(m[1])
		num, _ := strconv.Atoi(m[2])
		if ext, ok := want[[2]int{page, num}]; ok && ext == m[3] && page <= len(files) {
			files[page-1] = filepath.Join(dir, e.Name())
		}
	}
	return nil
}

// renderRest renders every page without a file yet, one pdftoppm call per
// run of consecutive pages.
func renderRest(ctx context.Context, bin, pdfPath, tmp string, files []string) error {
	dir := filepath.Join(tmp, "render")
	for start := 0; start < len(files); {
		if files[start] != "" {
			start++
			continue
		}
		end := start
		for end+1 < len(files) && files[end+1] == "" {
			end++
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if _, err := runTool(ctx, bin, "-r", strconv.Itoa(renderDPI), "-png",
			"-f", strconv.Itoa(start+1), "-l", strconv.Itoa(end+1), pdfPath, filepath.Join(dir, "r")); err != nil {
			return err
		}
		start = end + 1
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		m := renderName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		page, _ := strconv.Atoi(m[1])
		if page >= 1 && page <= len(files) && files[page-1] == "" {
			files[page-1] = filepath.Join(dir, e.Name())
		}
	}
	for i, f := range files {
		if f == "" {
			return fmt.Errorf("pdftoppm wrote no image for page %d", i+1)
		}
	}
	return nil
}

// placePages moves each finished page into destDir under its final
// name. If one move fails, the pages already placed are removed again.
func placePages(files []string, destDir string, firstIndex int) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	placed := make([]string, 0, len(files))
	for i, src := range files {
		dst := filepath.Join(destDir, layout.ImageName(firstIndex+i, filepath.Ext(src)[1:]))
		if err := moveFile(src, dst); err != nil {
			for _, p := range placed {
				os.Remove(p)
			}
			return err
		}
		placed = append(placed, dst)
	}
	return nil
}

// moveFile renames src to dst, copying through a hidden .part file when
// the two are on different filesystems.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	part := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".part")
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(part)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if err := os.Rename(part, dst); err != nil {
		os.Remove(part)
		return err
	}
	return nil
}
