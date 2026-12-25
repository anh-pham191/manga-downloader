package comments

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/anhpham/downloader/internal/layout"
)

// WritePage renders cs as a chapter's comments page in chDir. The page
// is a PNG under layout.LegacyCommentsFilename; pageformat.ConvertDir
// turns it into layout.CommentsFilename with the chapter's other pages.
// No comments means no page, and no error.
func WritePage(chDir string, cs []Comment) error {
	if len(cs) == 0 {
		return nil
	}
	f, err := os.Create(filepath.Join(chDir, layout.LegacyCommentsFilename))
	if err != nil {
		return err
	}
	return finish(f, Render(cs, f))
}

// WritePageComments renders cs, the comments on the chapter's page-th
// image, as a comments page in chDir named layout.PageCommentsName, so
// it sorts straight after that image. Its heading names the page
// (PageCommentsTitle). No comments means no page, and no error.
func WritePageComments(chDir string, page int, cs []Comment) error {
	if len(cs) == 0 {
		return nil
	}
	return writePNG(filepath.Join(chDir, layout.PageCommentsName(page, "png")), PageCommentsTitle(page, len(cs)), cs)
}

// PageCommentsTitle is the heading of a page's comments page.
func PageCommentsTitle(page, n int) string {
	return fmt.Sprintf("Bình Luận trang %d (%d)", page, n)
}

func writePNG(p, title string, cs []Comment) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	return finish(f, RenderTitled(title, cs, f))
}

// finish closes a page file, removing it when rendering failed.
func finish(f *os.File, renderErr error) error {
	if renderErr != nil {
		f.Close()
		os.Remove(f.Name())
		return renderErr
	}
	return f.Close()
}
