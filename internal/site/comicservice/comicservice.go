// Package comicservice adapts sites built on the "ComicService.asmx"
// comic platform to the site.Site interface. The chapter list comes
// from the platform's JSON service; chapter pages are HTML with lazily
// loaded images on a separate CDN host.
package comicservice

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/site"
)

// Site implements site.Site for comicservice sites. Logger, when set,
// receives a line for each chapter the list numbers by position or
// skips, and for each chapter page whose image count differs from the
// list's. pages maps each listed chapter URL to the list's image count.
type Site struct {
	Fetcher fetcher.Fetcher
	Logger  *log.Logger

	mu    sync.Mutex
	pages map[string]int
}

// ListChapters asks the platform's chapter-list service for every
// chapter: the title page links only the newest and paginates the rest.
// The fetcher's default headers are enough for the service.
func (s *Site) ListChapters(ctx context.Context, mangaURL string) ([]site.Chapter, error) {
	endpoint, err := chaptersEndpoint(mangaURL)
	if err != nil {
		return nil, err
	}
	resp, err := s.Fetcher.Get(ctx, fetcher.Request{URL: endpoint, Referer: mangaURL})
	if err != nil {
		return nil, fmt.Errorf("fetch chapter list %s: %w", endpoint, err)
	}
	chapters, pages, err := ParseChapterList(resp.Body, mangaURL, s.Logger)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.pages == nil {
		s.pages = map[string]int{}
	}
	for u, n := range pages {
		s.pages[u] = n
	}
	s.mu.Unlock()
	return chapters, nil
}

// ChapterImages reads a chapter page. When ListChapters gave a page
// count for the chapter and the page holds a different number of
// images, it logs a warning and still returns what the page holds. A
// page with no images for a chapter the list says has some is a
// selector error, never an empty chapter.
func (s *Site) ChapterImages(ctx context.Context, c site.Chapter) ([]site.ImageRef, error) {
	resp, err := s.Fetcher.Get(ctx, fetcher.Request{URL: c.URL, Referer: c.URL})
	if err != nil {
		return nil, fmt.Errorf("fetch chapter page %s: %w", c.URL, err)
	}
	s.mu.Lock()
	listed, ok := s.pages[c.URL]
	s.mu.Unlock()
	refs, err := ParseChapterImages(resp.Body, c.URL)
	if errors.Is(err, site.ErrEmptyChapter) && listed > 0 {
		return nil, fmt.Errorf("chapter %s shows no page images but the chapter list says %d — selectors may need updating", c.URL, listed)
	}
	if err != nil {
		return nil, err
	}
	if ok && listed != len(refs) && s.Logger != nil {
		s.Logger.Printf("warning: %s: page has %d images, chapter list says %d", c.URL, len(refs), listed)
	}
	return refs, nil
}

// Search is not offered for comicservice sites; `discover` stays on
// the original source.
func (s *Site) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, fmt.Errorf("title search on this site: %w", errors.ErrUnsupported)
}

// Slug returns <slug> from a title or chapter URL of the form
// `/truyen-tranh/<slug>[/...]`.
func Slug(mangaURL string) (string, error) {
	u, err := url.Parse(mangaURL)
	if err != nil {
		return "", fmt.Errorf("parse manga url: %w", err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "truyen-tranh" || parts[1] == "" {
		return "", fmt.Errorf("manga url %s is not /truyen-tranh/<slug>", mangaURL)
	}
	return parts[1], nil
}

// chaptersEndpoint returns the chapter-list service URL on the manga
// URL's host.
func chaptersEndpoint(mangaURL string) (string, error) {
	slug, err := Slug(mangaURL)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(mangaURL) // Slug has parsed it already
	endpoint := url.URL{
		Scheme:   u.Scheme,
		Host:     u.Host,
		Path:     "/Comic/Services/ComicService.asmx/ChapterList",
		RawQuery: url.Values{"slug": {slug}}.Encode(),
	}
	return endpoint.String(), nil
}
