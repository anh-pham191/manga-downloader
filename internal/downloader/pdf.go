package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/gdrive"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/site"
)

// hasPDF reports whether any ref is a PDF. A chapter that has one must
// consist only of PDFs; fetchPDFs checks that.
func hasPDF(refs []site.ImageRef) bool {
	for _, r := range refs {
		if r.Kind == site.KindPDF {
			return true
		}
	}
	return false
}

// fetchPDFs downloads each Drive PDF in refs and writes its pages into
// destDir, numbering each part's pages on from the part before it (a
// volume may be split across several files). One PDF is a whole run of
// pages, so unlike a single image a refused or unreadable PDF fails the
// chapter, which then has no .ok and is retried on the next run.
func fetchPDFs(ctx context.Context, refs []site.ImageRef, destDir string, f fetcher.Fetcher) error {
	files := make([]gdrive.File, len(refs))
	for i, r := range refs {
		if r.Kind != site.KindPDF {
			return errors.New("chapter mixes PDF and image pages")
		}
		file, ok := gdrive.FileID(r.URL)
		if !ok {
			return fmt.Errorf("PDF link is not a Google Drive file: %s", r.URL)
		}
		files[i] = file
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	next := 1
	for i, file := range files {
		n, err := fetchPDF(ctx, f, file, destDir, next)
		if err != nil {
			return fmt.Errorf("PDF %d of %d: %w", i+1, len(files), err)
		}
		next += n
	}
	return nil
}

// fetchPDF downloads one Drive file and extracts its pages into destDir
// from firstIndex, returning the page count. The PDF goes to the system
// temp dir, never the scratch tree, so a crash cannot leave it where it
// would be archived or collide with another chapter's.
func fetchPDF(ctx context.Context, f fetcher.Fetcher, file gdrive.File, destDir string, firstIndex int) (int, error) {
	body, err := gdrive.Download(ctx, f, file)
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp("", "pdfpages-*.pdf")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return pdfpages.Extract(ctx, tmp.Name(), destDir, firstIndex)
}
