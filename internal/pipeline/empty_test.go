package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/site"
)

// emptySite lists its chapters and answers ChapterImages with
// site.ErrEmptyChapter for the chapter URLs in empty, and one image for
// the rest. It records which chapters were asked for.
type emptySite struct {
	chs   []site.Chapter
	empty map[string]bool
	mu    sync.Mutex
	asked []string
}

func (s *emptySite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	return s.chs, nil
}
func (s *emptySite) ChapterImages(_ context.Context, c site.Chapter) ([]site.ImageRef, error) {
	s.mu.Lock()
	s.asked = append(s.asked, c.URL)
	s.mu.Unlock()
	if s.empty[c.URL] {
		return nil, fmt.Errorf("no pages at %s: %w", c.URL, site.ErrEmptyChapter)
	}
	return []site.ImageRef{{URL: "https://example.com/x.jpg", Referer: c.URL}}, nil
}
func (s *emptySite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

// A chapter the site has published with no pages yet is skipped, not
// failed: the run succeeds, the good chapter is staged, the empty one is
// counted and logged, and the next run asks for it again.
func TestRunResult_EmptyChapterIsSkippedNotFailed(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	chs := []site.Chapter{
		{Number: "5", URL: "https://example.com/manga/sample-manga/tap-5/"},
		{Number: "5.1", URL: "https://example.com/manga/sample-manga/tap-5_1/"},
	}
	s := &emptySite{chs: chs, empty: map[string]bool{chs[1].URL: true}}
	var logs bytes.Buffer
	opts := Opts{
		Mode: SyncManga, MangaURL: "https://example.com/manga/sample-manga/", Root: root, Name: "m",
		Concurrency: 2, Site: s, Fetcher: &countingFetcher{image: testJPEG(t)},
		NoComments: true, Logger: log.New(&logs, "", 0),
	}

	res, err := RunResult(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunResult: %v (an empty chapter must not fail the run)", err)
	}
	if res.Empty != 1 || res.Failed != 0 || res.NewChapters != 1 {
		t.Fatalf("result = %+v, want Empty 1, Failed 0, NewChapters 1", res)
	}

	width := layout.Width(chs)
	good := layout.Folder("", chs[0].Number, width)
	empty := layout.Folder("", chs[1].Number, width)
	var sawGood bool
	for _, name := range archiveNames(t, filepath.Join(root, "m.cbz")) {
		if strings.HasPrefix(name, good+"/") {
			sawGood = true
		}
		if strings.HasPrefix(name, empty+"/") {
			t.Errorf("empty chapter staged: %s", name)
		}
	}
	if !sawGood {
		t.Errorf("good chapter %s not staged", good)
	}
	want := "warning: " + empty + " has no content on the site yet; skipped"
	if !strings.Contains(logs.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, logs.String())
	}
	if strings.Contains(logs.String(), "failed") {
		t.Errorf("an empty chapter must not be logged as failed:\n%s", logs.String())
	}

	// The empty chapter has no .ok and is not in the archive, so a later
	// run tries it again.
	s.asked = nil
	res, err = RunResult(context.Background(), opts)
	if err != nil {
		t.Fatalf("second RunResult: %v", err)
	}
	if len(s.asked) != 1 || s.asked[0] != chs[1].URL || res.Empty != 1 {
		t.Fatalf("second run asked %v (Empty %d), want only the empty chapter retried", s.asked, res.Empty)
	}
}
