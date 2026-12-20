package translate

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anhpham/downloader/internal/archive"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/pageformat"
)

// PackResult lists chapter work-folder names by what pack did with
// them. Skipped chapters are already in the archive and were left
// alone; NotReady chapters are held or unfinished; Failed chapters have
// a page that is not a readable image and were not packed.
type PackResult struct{ Packed, Skipped, NotReady, Failed []string }

// packCandidate is one chapter work folder within the requested range.
type packCandidate struct {
	folder string // work-folder name, e.g. chap-0227-5
	number string // published number, e.g. 227.5
}

// Pack adds every READY chapter under work, numbered from from to to
// (0 leaves that end open), to the archive at cbz as AVIF pages. A
// chapter already in the archive is never replaced: it is listed as
// Skipped and its entries stay byte for byte as they were. Chapters
// marked PACKED by an earlier pack are not listed at all. A chapter with
// a page that is not a readable image is listed as Failed and not
// packed. When nothing is packed the archive is not touched, and is not
// created.
func Pack(ctx context.Context, work, cbz string, from, to float64) (PackResult, error) {
	var res PackResult
	chapters, err := packChapters(work, from, to)
	if err != nil {
		return res, err
	}
	insp, err := archive.Inspect(cbz)
	if err != nil {
		return res, fmt.Errorf("inspect %s: %w", cbz, err)
	}
	width := insp.InferredWidth()

	type staged struct{ folder, name string }
	var ready []staged
	for _, ch := range chapters {
		dir := filepath.Join(work, ch.folder)
		if done(filepath.Join(dir, packedFile)) {
			continue
		}
		if !done(filepath.Join(dir, readyFile)) {
			res.NotReady = append(res.NotReady, ch.folder)
			continue
		}
		name := archiveFolder(ch, width)
		if insp.Have[name] {
			res.Skipped = append(res.Skipped, ch.folder)
			continue
		}
		ready = append(ready, staged{ch.folder, name})
	}
	if len(ready) == 0 {
		return res, nil
	}

	tmp, err := os.MkdirTemp("", "translate-pack-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)

	var packed []staged
	for _, s := range ready {
		dst := filepath.Join(tmp, s.name)
		if err := stagePages(filepath.Join(work, s.folder, "out"), dst); err != nil {
			return res, fmt.Errorf("%s: %w", s.folder, err)
		}
		skipped, err := pageformat.ConvertDir(ctx, dst)
		if err != nil {
			return res, fmt.Errorf("%s: convert: %w", s.folder, err)
		}
		// A lettered page that is not a readable image would go into the
		// archive as a notice page, and a chapter in the archive is never
		// replaced: leave it out (no .ok) so it can be fixed and packed
		// later. A page the encoder rejected keeps its own bytes, which
		// is fine.
		if hasNotice(skipped) {
			res.Failed = append(res.Failed, s.folder)
			continue
		}
		if err := os.WriteFile(filepath.Join(dst, ".ok"), nil, 0o644); err != nil {
			return res, err
		}
		packed = append(packed, s)
	}
	if len(packed) == 0 {
		return res, nil
	}
	if err := archive.StageAndRename(cbz, tmp); err != nil {
		return res, fmt.Errorf("write %s: %w", cbz, err)
	}
	for _, s := range packed {
		if err := writeAtomic(filepath.Join(work, s.folder, packedFile), nil); err != nil {
			return res, err
		}
		res.Packed = append(res.Packed, s.folder)
	}
	return res, nil
}

// packChapters lists the chapter work folders under work whose number
// lies in [from, to], sorted by name. Zero leaves an end open.
func packChapters(work string, from, to float64) ([]packCandidate, error) {
	names, err := listChapters(work, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]packCandidate, len(names))
	for i, name := range names {
		number, _, _ := chapterNumber(name)
		out[i] = packCandidate{folder: name, number: number}
	}
	return out, nil
}

// archiveFolder names the chapter's folder inside the archive. It
// follows the archive's existing zero-padding when it has one, so a
// chapter is matched against, and added beside, its neighbours under
// one naming; an archive with no chapter folders gets the downloader's
// usual four digits.
func archiveFolder(ch packCandidate, width int) string {
	if width == 0 {
		width = 4
	}
	return layout.Folder("", ch.number, width)
}

// stagePages copies the pages in src to dst as 001.<ext>, 002.<ext> …
// in name order. Dotfiles and folders are left out.
func stagePages(src, dst string) error {
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	i := 0
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		i++
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(e.Name()), "."))
		if ext == "" {
			ext = "img"
		}
		if err := copyFile(filepath.Join(src, e.Name()), filepath.Join(dst, layout.ImageName(i, ext))); err != nil {
			return err
		}
	}
	if i == 0 {
		return fmt.Errorf("no pages in %s", src)
	}
	return nil
}

// hasNotice reports whether ConvertDir replaced any page with a notice.
func hasNotice(skipped []pageformat.SkippedPage) bool {
	for _, p := range skipped {
		if !p.Kept {
			return true
		}
	}
	return false
}
