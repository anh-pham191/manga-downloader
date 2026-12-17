package site

import (
	"context"
	"errors"
	"fmt"
)

// ErrEmptyChapter is returned by ChapterImages when the chapter page is
// published and readable but holds no pages yet (a placeholder line of
// text, say). Callers skip the chapter rather than fail it, and try it
// again on a later run.
var ErrEmptyChapter = errors.New("chapter has no content yet")

// Chapter is one published chapter of a manga.
type Chapter struct {
	Number string // as published — "1", "227", "227.5"
	Title  string // optional
	URL    string
}

// ImageKind says what an ImageRef's URL holds.
type ImageKind int

const (
	// KindImage is one page image. It is the zero value, so adapters
	// that only serve images never set it.
	KindImage ImageKind = iota
	// KindPDF is a document holding many pages (a whole chapter or
	// volume), which the downloader splits into page images.
	KindPDF
)

// String names the kind for logs and test failures.
func (k ImageKind) String() string {
	switch k {
	case KindImage:
		return "image"
	case KindPDF:
		return "pdf"
	default:
		return fmt.Sprintf("ImageKind(%d)", int(k))
	}
}

// ImageRef is one image to download, plus the referer the source
// site requires for hot-link protection.
type ImageRef struct {
	URL     string
	Referer string
	Kind    ImageKind
}

// SearchHit is one result from the site's title search.
type SearchHit struct {
	Title string
	URL   string
}

// Site is a per-source-site adapter: it knows the URL conventions
// and HTML selectors of one site, and nothing else.
type Site interface {
	ListChapters(ctx context.Context, mangaURL string) ([]Chapter, error)
	ChapterImages(ctx context.Context, chapter Chapter) ([]ImageRef, error)

	// Search queries the site's title search. baseURL is any URL on the
	// site; the adapter derives scheme+host from it.
	Search(ctx context.Context, baseURL, query string) ([]SearchHit, error)
}
