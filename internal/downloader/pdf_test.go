package downloader

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/gdrive"
	"github.com/anhpham/downloader/internal/site"
)

type refsSite struct{ refs []site.ImageRef }

func (s refsSite) ListChapters(context.Context, string) ([]site.Chapter, error) { return nil, nil }
func (s refsSite) ChapterImages(context.Context, site.Chapter) ([]site.ImageRef, error) {
	return s.refs, nil
}
func (s refsSite) Search(context.Context, string, string) ([]site.SearchHit, error) { return nil, nil }

// htmlFetcher answers every request with an HTML page and records it.
type htmlFetcher struct{ got []string }

func (f *htmlFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.got = append(f.got, req.URL)
	return &fetcher.Response{Body: []byte("<html><head><title>Sorry</title></head></html>")}, nil
}
func (f *htmlFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return nil, errors.New("unexpected POST")
}

func pdfRef(raw string) site.ImageRef {
	return site.ImageRef{URL: raw, Referer: "https://example.com/c/", Kind: site.KindPDF}
}

func TestFetchChapterImages_PDFRefusalFailsChapter(t *testing.T) {
	dir := t.TempDir()
	f := &htmlFetcher{}
	s := refsSite{refs: []site.ImageRef{pdfRef("https://drive.google.com/file/d/abc/preview")}}
	_, err := FetchChapterImages(context.Background(), s, site.Chapter{Number: "1", URL: "https://example.com/c/"}, dir, f)
	if !errors.Is(err, gdrive.ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("refused chapter left %d files, want none", len(entries))
	}
}

func TestFetchChapterImages_PDFRefsMustAllBePDF(t *testing.T) {
	f := &htmlFetcher{}
	s := refsSite{refs: []site.ImageRef{
		pdfRef("https://drive.google.com/file/d/abc/preview"),
		{URL: "https://example.com/001.jpg"},
	}}
	_, err := FetchChapterImages(context.Background(), s, site.Chapter{Number: "1", URL: "https://example.com/c/"}, t.TempDir(), f)
	if err == nil || !strings.Contains(err.Error(), "mixes") {
		t.Fatalf("err = %v, want a mixed-refs error", err)
	}
	if len(f.got) != 0 {
		t.Fatalf("fetched %v before rejecting the refs", f.got)
	}
}

func TestFetchChapterImages_PDFRefNotOnDriveFails(t *testing.T) {
	f := &htmlFetcher{}
	s := refsSite{refs: []site.ImageRef{pdfRef("https://example.com/volume-1.pdf")}}
	_, err := FetchChapterImages(context.Background(), s, site.Chapter{Number: "1", URL: "https://example.com/c/"}, t.TempDir(), f)
	if err == nil || !strings.Contains(err.Error(), "example.com/volume-1.pdf") {
		t.Fatalf("err = %v, want an error naming the link", err)
	}
	if len(f.got) != 0 {
		t.Fatalf("fetched %v for a link that is not a Drive file", f.got)
	}
}
