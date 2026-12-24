package comments

import (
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
	p := filepath.Join(chDir, layout.LegacyCommentsFilename)
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	if err := Render(cs, f); err != nil {
		f.Close()
		os.Remove(p)
		return err
	}
	return f.Close()
}
