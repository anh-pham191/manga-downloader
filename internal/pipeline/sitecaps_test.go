package pipeline

import (
	"archive/zip"
	"context"
	"errors"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/site"
)

// countingFetcher serves image bytes for .jpg URLs and records every
// other request, which on a comments-less site must never happen.
type countingFetcher struct {
	image []byte
	mu    sync.Mutex
	pages []string // non-image GETs
	posts []string
}

func (f *countingFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	if u, err := url.Parse(req.URL); err == nil && strings.HasSuffix(u.Path, ".jpg") {
		return &fetcher.Response{Body: f.image, ContentType: "image/jpeg"}, nil
	}
	f.mu.Lock()
	f.pages = append(f.pages, req.URL)
	f.mu.Unlock()
	return &fetcher.Response{Body: []byte("<html></html>"), ContentType: "text/html"}, nil
}

func (f *countingFetcher) Post(_ context.Context, req fetcher.Request, _ url.Values) (*fetcher.Response, error) {
	f.mu.Lock()
	f.posts = append(f.posts, req.URL)
	f.mu.Unlock()
	return &fetcher.Response{}, nil
}

// panicSite fails the test if the run asks it for anything.
type panicSite struct{ t *testing.T }

func (s panicSite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	s.t.Fatal("ListChapters must not be called")
	return nil, nil
}
func (s panicSite) ChapterImages(context.Context, site.Chapter) ([]site.ImageRef, error) {
	s.t.Fatal("ChapterImages must not be called")
	return nil, nil
}
func (s panicSite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

func archiveNames(t *testing.T, path string) []string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

func TestRunResult_NoCommentsPlansNoRenderAndNeverScrapes(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	f := &countingFetcher{image: testJPEG(t)}
	one := []site.Chapter{{Number: "1", URL: "https://example.com/m/1"}}
	both := append(one, site.Chapter{Number: "2", URL: "https://example.com/m/2"})
	opts := Opts{
		Mode: SyncManga, MangaURL: "https://example.com/m", Root: root, Name: "m",
		Concurrency: 1, Site: &fakeSite{chs: one}, Fetcher: f, NoComments: true,
	}
	if _, err := RunResult(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	// Chapter 1 is archived with no comments page. With comments on, a
	// second sync-manga would plan a Render task for it.
	opts.Site = &fakeSite{chs: both}
	res, err := RunResult(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.NewChapters != 1 {
		t.Fatalf("NewChapters = %d, want 1", res.NewChapters)
	}
	if len(f.pages) != 0 || len(f.posts) != 0 {
		t.Fatalf("comments were fetched: GET %v POST %v", f.pages, f.posts)
	}
	width := layout.Width(both)
	want := []string{
		layout.Folder("", "1", width) + "/001.avif",
		layout.Folder("", "2", width) + "/001.avif",
	}
	got := archiveNames(t, filepath.Join(root, "m.cbz"))
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("archive = %v, want %v", got, want)
	}
}

func TestRunResult_SyncCommentsOnCommentlessSiteDoesNothing(t *testing.T) {
	root := t.TempDir()
	var logged strings.Builder
	opts := Opts{
		Mode: SyncComments, MangaURL: "https://example.com/m", Root: root, Name: "m",
		Site: panicSite{t}, Fetcher: &countingFetcher{}, NoComments: true,
		Logger: log.New(&logged, "", 0),
	}
	res, err := RunResult(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if res != (Result{}) {
		t.Fatalf("res = %+v, want zero", res)
	}
	if !strings.Contains(logged.String(), "no comments") {
		t.Fatalf("want a log line saying the site has no comments, got %q", logged.String())
	}
}

func TestRunResult_PreflightFailsBeforeDownload(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	f := &countingFetcher{image: testJPEG(t)}
	boom := errors.New("tool missing")
	calls := 0
	opts := Opts{
		Mode: SyncManga, MangaURL: "https://example.com/m", Root: root, Name: "m",
		Concurrency: 1, Site: &fakeSite{chs: []site.Chapter{{Number: "1", URL: "https://example.com/m/1"}}},
		Fetcher: f, NoComments: true,
		Preflight: func() error { calls++; return boom },
	}
	_, err := RunResult(context.Background(), opts)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the preflight error", err)
	}
	if calls != 1 {
		t.Fatalf("preflight ran %d times, want 1", calls)
	}
}

func TestRunResult_PreflightSkippedWhenNothingToDo(t *testing.T) {
	root := t.TempDir()
	opts := Opts{
		Mode: SyncManga, MangaURL: "https://example.com/m", Root: root, Name: "m",
		Site: &fakeSite{}, Fetcher: &countingFetcher{},
		Preflight: func() error { t.Fatal("preflight must not run with no tasks"); return nil },
	}
	if _, err := RunResult(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
}
