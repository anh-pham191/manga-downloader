// Package packpages packs chapter pages collected by hand (saved from a
// browser, recovered from a web archive) into a library archive, stored
// the way downloaded chapters are: AVIF pages numbered 001.avif on, each
// page's reader comments right after it (003_comments.avif), and the
// chapter's own comments as its zzz-comments page.
package packpages

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gofrs/flock"

	"github.com/anhpham/downloader/internal/archive"
	"github.com/anhpham/downloader/internal/comments"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/site"
)

// ErrAnotherInstance means another process holds the archive's lock.
var ErrAnotherInstance = errors.New("another downloader is running")

// Opts says what to pack and where.
type Opts struct {
	Name     string // archive name: <Root>/<Name>.cbz
	PagesDir string // one chap-NNNN[-N] folder per chapter
	Root     string // library folder
	From, To int    // chapter range; 0 is no bound
	// Warn receives warnings that do not fail a chapter, such as a
	// comment image that cannot be read. nil discards them.
	Warn io.Writer
}

// Failure is a chapter that was not packed, and why.
type Failure struct {
	Folder string
	Err    error
}

// Result lists chapters by their folder name in the archive.
type Result struct {
	Packed  []string
	Skipped []string // already in the archive; left as they were
	Failed  []Failure
}

// Run packs every chapter of opts.PagesDir that the archive does not
// hold yet. A chapter already in the archive is never replaced, and a
// chapter with a page that is not a readable image is not packed at
// all. When nothing is packed the archive is not touched, or created.
// Folder widths follow the archive's, like the sync commands.
func Run(ctx context.Context, opts Opts) (Result, error) {
	var res Result
	chapters, err := scan(opts.PagesDir)
	if err != nil {
		return res, fmt.Errorf("read pages: %w", err)
	}

	if err := os.MkdirAll(opts.Root, 0o755); err != nil {
		return res, err
	}
	// The same lock as the sync commands, so update-all cannot stage
	// into the archive while this run does.
	lockPath := filepath.Join(opts.Root, opts.Name+".cbz.lock")
	lock := flock.New(lockPath)
	got, err := lock.TryLock()
	if err != nil {
		return res, err
	}
	if !got {
		return res, ErrAnotherInstance
	}
	defer func() {
		lock.Unlock()
		os.Remove(lockPath)
	}()

	cbzPath := filepath.Join(opts.Root, opts.Name+".cbz")
	insp, err := archive.Inspect(cbzPath)
	if err != nil {
		return res, fmt.Errorf("inspect: %w", err)
	}
	width := insp.InferredWidth()
	if width == 0 {
		listed := make([]site.Chapter, len(chapters))
		for i, c := range chapters {
			listed[i] = site.Chapter{Number: c.Number}
		}
		width = layout.Width(listed)
	}

	type planned struct {
		src    sourceChapter
		folder string
	}
	var todo []planned
	seen := map[string]string{}
	for _, c := range chapters {
		if !inRange(c.Number, opts.From, opts.To) {
			continue
		}
		folder := layout.Folder("", c.Number, width)
		switch {
		case insp.Have[folder]:
			res.Skipped = append(res.Skipped, folder)
		case seen[folder] != "":
			res.Failed = append(res.Failed, Failure{folder, fmt.Errorf("%s is the same chapter as %s", c.Dir, seen[folder])})
		case len(c.Pages) == 0:
			res.Failed = append(res.Failed, Failure{folder, fmt.Errorf("%s holds no pages", c.Dir)})
		default:
			todo = append(todo, planned{c, folder})
		}
		seen[folder] = c.Dir
	}
	if len(todo) == 0 {
		return res, nil
	}

	if err := pageformat.CheckEncoder(); err != nil {
		return res, fmt.Errorf("check encoder: %w", err)
	}
	// A scratch folder of its own: the sync commands' scratch may hold
	// .ok chapters of theirs, which StageAndRename would take too.
	scratch, err := os.MkdirTemp(opts.Root, "."+opts.Name+".pack-pages-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(scratch)

	for _, p := range todo {
		chDir := filepath.Join(scratch, p.folder)
		err := prepareChapter(ctx, p.src, chDir, opts.Warn)
		var bad chapterError
		switch {
		case errors.As(err, &bad):
			res.Failed = append(res.Failed, Failure{p.folder, bad.err})
			if err := os.RemoveAll(chDir); err != nil {
				return res, err
			}
		case err != nil:
			return res, fmt.Errorf("%s: %w", p.folder, err)
		default:
			res.Packed = append(res.Packed, p.folder)
		}
	}
	sort.SliceStable(res.Failed, func(i, j int) bool { return res.Failed[i].Folder < res.Failed[j].Folder })
	if len(res.Packed) == 0 {
		return res, nil
	}
	if err := archive.StageAndRename(cbzPath, scratch); err != nil {
		return Result{Skipped: res.Skipped, Failed: res.Failed}, fmt.Errorf("stage: %w", err)
	}
	return res, nil
}

// chapterError is a fault in one chapter's own files: that chapter is
// listed as failed and the others go on.
type chapterError struct{ err error }

func (e chapterError) Error() string { return e.err.Error() }

// prepareChapter fills chDir with the chapter's pages as 001.<ext> on,
// renders each page's comments page (layout.PageCommentsName, right
// after the page) and the chapter's (zzz-comments), comment images
// included, converts everything to AVIF and marks the folder .ok for
// archive.StageAndRename. A bad comments file or a page that cannot be
// read, or is not a readable image, is a chapterError.
func prepareChapter(ctx context.Context, src sourceChapter, chDir string, warn io.Writer) error {
	if src.CommentsErr != nil {
		return chapterError{src.CommentsErr}
	}
	chapterComments, pageComments := buildComments(src.Comments, src, warn)
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		return err
	}
	original := map[string]string{}
	for i, name := range src.Pages {
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		numbered := layout.ImageName(i+1, ext)
		original[numbered] = name
		raw, err := os.ReadFile(filepath.Join(src.Path, name))
		if err != nil {
			return chapterError{fmt.Errorf("%s: %w", src.Dir, err)}
		}
		if err := os.WriteFile(filepath.Join(chDir, numbered), raw, 0o644); err != nil {
			return err
		}
	}
	for page, cs := range pageComments {
		if page > len(src.Pages) && warn != nil {
			fmt.Fprintf(warn, "warning: %s: comments for page %d, but the chapter has %d pages; they follow the last page\n", src.Dir, page, len(src.Pages))
		}
		if err := comments.WritePageComments(chDir, page, cs); err != nil {
			return chapterError{fmt.Errorf("render page %d comments: %w", page, err)}
		}
	}
	if err := comments.WritePage(chDir, chapterComments); err != nil {
		return chapterError{fmt.Errorf("render comments: %w", err)}
	}
	skipped, err := pageformat.ConvertDir(ctx, chDir)
	if err != nil {
		return err
	}
	// ConvertDir puts a notice in the slot of a page it cannot read;
	// a hand-collected chapter is packed whole or not at all. A page
	// the encoder rejected keeps its original bytes and is still a page.
	var unreadable []string
	for _, s := range skipped {
		if !s.Kept && !layout.IsCommentsEntry(s.Name) && !layout.IsPageCommentsEntry(s.Name) {
			unreadable = append(unreadable, original[s.Name])
		}
	}
	if len(unreadable) > 0 {
		return chapterError{fmt.Errorf("%s: not a readable image: %s", src.Dir, strings.Join(unreadable, ", "))}
	}
	return os.WriteFile(filepath.Join(chDir, ".ok"), nil, 0o644)
}
