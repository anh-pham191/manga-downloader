// Package madara adapts sites built on the WordPress "Madara" manga
// theme to the site.Site interface. A chapter page holds either the
// theme's page images or one Google Drive PDF per chapter or volume.
package madara

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/site"
)

// Site implements site.Site for Madara sites. Logger, when set,
// receives a line for each chapter link the list parser numbers by
// position or drops.
type Site struct {
	Fetcher fetcher.Fetcher
	Logger  *log.Logger
}

// ListChapters asks the theme's AJAX endpoint for the full chapter
// list: the manga page itself only carries the first and last links.
// The real fetcher's Post already sends `X-Requested-With`, which the
// endpoint needs.
func (s *Site) ListChapters(ctx context.Context, mangaURL string) ([]site.Chapter, error) {
	endpoint, err := chaptersEndpoint(mangaURL)
	if err != nil {
		return nil, err
	}
	resp, err := s.Fetcher.Post(ctx, fetcher.Request{URL: endpoint, Referer: mangaURL}, url.Values{})
	if err != nil {
		return nil, fmt.Errorf("fetch chapter list: %w", err)
	}
	chapters, notes, err := ParseChapters(resp.Body, mangaURL)
	if s.Logger != nil {
		for _, n := range notes {
			s.Logger.Println(n)
		}
	}
	return chapters, err
}

func (s *Site) ChapterImages(ctx context.Context, c site.Chapter) ([]site.ImageRef, error) {
	resp, err := s.Fetcher.Get(ctx, fetcher.Request{URL: c.URL, Referer: c.URL})
	if err != nil {
		return nil, fmt.Errorf("fetch chapter page: %w", err)
	}
	return ParseChapterImages(resp.Body, c.URL)
}

// Search is not offered for Madara sites; `discover` stays on the
// original source.
func (s *Site) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, fmt.Errorf("title search on this site: %w", errors.ErrUnsupported)
}

// chaptersEndpoint returns `<manga URL>/ajax/chapters/`, with the
// manga URL's query and fragment removed.
func chaptersEndpoint(mangaURL string) (string, error) {
	u, err := url.Parse(mangaURL)
	if err != nil {
		return "", fmt.Errorf("parse manga url: %w", err)
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.RawFragment = ""
	u.Path = strings.TrimRight(u.Path, "/") + "/ajax/chapters/"
	u.RawPath = ""
	return u.String(), nil
}
