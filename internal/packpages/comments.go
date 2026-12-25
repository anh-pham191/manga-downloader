package packpages

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/anhpham/downloader/internal/comments"
	"github.com/anhpham/downloader/internal/pageformat"
)

// jsonComment is one entry of a chapter's comments.json. Page 0 is a
// comment on the whole chapter; any other page number is a comment on
// that page. Media names image files in the chapter folder attached to
// the comment.
type jsonComment struct {
	Page    int         `json:"page"`
	Name    string      `json:"name"`
	Body    string      `json:"body"`
	Media   []string    `json:"media"`
	Replies []jsonReply `json:"replies"`
}

type jsonReply struct {
	Name  string   `json:"name"`
	To    string   `json:"to"`
	Body  string   `json:"body"`
	Media []string `json:"media"`
}

// readComments parses a comments.json. A missing file means no
// comments; a file that does not parse, or a negative page, is an error.
func readComments(p string) ([]jsonComment, error) {
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var in []jsonComment
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("%s: %w", commentsFile, err)
	}
	for i, c := range in {
		if c.Page < 0 {
			return nil, fmt.Errorf("%s: comment %d has page %d; want 0 (whole chapter) or a page number", commentsFile, i+1, c.Page)
		}
	}
	return in, nil
}

// mediaNames is every media file name the comments refer to, cleaned,
// so the chapter's pages can leave them out.
func mediaNames(in []jsonComment) map[string]bool {
	out := map[string]bool{}
	for _, c := range in {
		for _, m := range c.Media {
			out[filepath.Clean(m)] = true
		}
		for _, r := range c.Replies {
			for _, m := range r.Media {
				out[filepath.Clean(m)] = true
			}
		}
	}
	return out
}

// buildComments splits comments into the chapter's own (page 0) and
// each page's, keeping file order within each. Text the renderer cannot
// draw is dropped (comments.DropUndrawable). Media are decoded from the
// chapter folder as stills; one that is missing, outside the folder or
// not a readable image is left out with a warning to warn, never
// failing the chapter.
func buildComments(in []jsonComment, src sourceChapter, warn io.Writer) (chapter []comments.Comment, pages map[int][]comments.Comment) {
	pages = map[int][]comments.Comment{}
	for _, c := range in {
		cm := comments.Comment{
			Name:  comments.DropUndrawable(c.Name),
			Body:  comments.DropUndrawable(c.Body),
			Media: loadMedia(c.Media, src, warn),
		}
		for _, r := range c.Replies {
			rc := comments.Comment{
				Name:    comments.DropUndrawable(r.Name),
				ReplyTo: comments.DropUndrawable(r.To),
				Body:    comments.DropUndrawable(r.Body),
				Media:   loadMedia(r.Media, src, warn),
			}
			if showable(rc) {
				cm.Replies = append(cm.Replies, rc)
			}
		}
		// A comment with nothing to show would only add an empty block, and
		// a page whose comments are all empty would get a blank comments page.
		if !showable(cm) && len(cm.Replies) == 0 {
			continue
		}
		if c.Page == 0 {
			chapter = append(chapter, cm)
		} else {
			pages[c.Page] = append(pages[c.Page], cm)
		}
	}
	return chapter, pages
}

// showable reports whether a comment has drawable text or an image of its own.
func showable(c comments.Comment) bool {
	return strings.TrimSpace(c.Body) != "" || len(c.Media) > 0
}

func loadMedia(names []string, src sourceChapter, warn io.Writer) []image.Image {
	var out []image.Image
	for _, name := range names {
		img, err := decodeMedia(src.Path, name)
		if err != nil {
			if warn != nil {
				fmt.Fprintf(warn, "warning: %s: comment image %s skipped: %v\n", src.Dir, name, err)
			}
			continue
		}
		out = append(out, img)
	}
	return out
}

func decodeMedia(dir, name string) (image.Image, error) {
	if !filepath.IsLocal(name) {
		return nil, errors.New("not a file in the chapter folder")
	}
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	return pageformat.DecodeStill(raw)
}
