package packpages

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// commentsFile is the one non-page file read from a chapter folder.
const commentsFile = "comments.json"

var chapterDirPattern = regexp.MustCompile(`^chap-(\d+)(?:-(\d+))?$`)

// pageExts are the page formats a hand-collected chapter may hold.
// pageformat sniffs the bytes anyway; the extension only decides what
// counts as a page, so stray files such as notes are left out.
var pageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// sourceChapter is one chapter folder of the pages directory.
type sourceChapter struct {
	Dir    string   // folder name, e.g. chap-0046-5
	Path   string   // absolute or caller-relative path to the folder
	Number string   // published number, e.g. "46.5"
	Pages  []string // page file names in reading order

	// Comments is the folder's comments.json, parsed; CommentsErr is
	// why it could not be, which fails the chapter.
	Comments    []jsonComment
	CommentsErr error
}

// scan lists the chapter folders of dir in chapter order. Folders not
// named chap-NNNN or chap-NNNN-N, and loose files, are ignored. A file
// that comments.json names as a comment's media is not a page.
func scan(dir string) ([]sourceChapter, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []sourceChapter
	for _, e := range ents {
		m := chapterDirPattern.FindStringSubmatch(e.Name())
		if !e.IsDir() || m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		number := strconv.Itoa(n)
		if m[2] != "" {
			number += "." + m[2]
		}
		p := filepath.Join(dir, e.Name())
		cs, cerr := readComments(filepath.Join(p, commentsFile))
		pages, err := pageFiles(p, mediaNames(cs))
		if err != nil {
			return nil, err
		}
		out = append(out, sourceChapter{Dir: e.Name(), Path: p, Number: number, Pages: pages, Comments: cs, CommentsErr: cerr})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return chapterValue(out[i].Number) < chapterValue(out[j].Number)
	})
	return out, nil
}

// pageFiles lists the pages of a chapter folder in reading order: by
// file name, comparing runs of digits as numbers, so 2.jpg comes before
// 10.jpg whether or not the names are zero-padded. Names in media are
// comment images, not pages.
func pageFiles(dir string, media map[string]bool) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || !pageExts[strings.ToLower(filepath.Ext(name))] || media[name] {
			continue
		}
		out = append(out, name)
	}
	sort.SliceStable(out, func(i, j int) bool { return naturalLess(out[i], out[j]) })
	return out, nil
}

// naturalLess orders names with digit runs compared by value; names
// that compare equal that way fall back to byte order.
func naturalLess(a, b string) bool {
	x, y := a, b
	for x != "" && y != "" {
		dx, dy := isDigit(x[0]), isDigit(y[0])
		if dx && dy {
			nx, restX := digitRun(x)
			ny, restY := digitRun(y)
			tx, ty := strings.TrimLeft(nx, "0"), strings.TrimLeft(ny, "0")
			if len(tx) != len(ty) {
				return len(tx) < len(ty)
			}
			if tx != ty {
				return tx < ty
			}
			x, y = restX, restY
			continue
		}
		if x[0] != y[0] {
			return x[0] < y[0]
		}
		x, y = x[1:], y[1:]
	}
	if len(x) != len(y) {
		return len(x) < len(y)
	}
	return a < b
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitRun(s string) (string, string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// chapterValue is a chapter number as a float, "46.5" → 46.5.
func chapterValue(number string) float64 {
	v, _ := strconv.ParseFloat(number, 64)
	return v
}

// inRange applies --from and --to the way the sync commands do: 0 is
// no bound, and a half chapter past --to is outside it.
func inRange(number string, from, to int) bool {
	v := chapterValue(number)
	return (from == 0 || v >= float64(from)) && (to == 0 || v <= float64(to))
}
