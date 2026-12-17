package pipeline

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/site"
	sourcesite "github.com/anhpham/downloader/internal/site/source"
)

// requireEncoder skips a test that needs avifenc when it is not
// installed.
func requireEncoder(t *testing.T) {
	t.Helper()
	if err := pageformat.CheckEncoder(); err != nil {
		t.Skip(err)
	}
}

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 16, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 16), uint8(y * 10), 128, 255})
		}
	}
	return img
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func chapterHTML(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../comments/testdata/chapter-with-comments.html")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// assertOnlyAVIF checks dir holds exactly want (sorted names) and that
// every name other than .ok sniffs as AVIF.
func assertOnlyAVIF(t *testing.T, dir string, want []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("chapter dir = %v, want %v", got, want)
	}
	for _, name := range got {
		if name == ".ok" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if f := pageformat.Sniff(b); f != pageformat.AVIF {
			t.Errorf("%s sniffs as %v, want AVIF", name, f)
		}
	}
}

// fixturePages is the number of images in chapter-with-comments.html.
const fixturePages = 16

// wantChapter is the chapter dir after a fixture chapter is converted:
// every image and the comments page as AVIF, plus .ok.
func wantChapter() []string {
	want := []string{".ok"}
	for i := 1; i <= fixturePages; i++ {
		want = append(want, layout.ImageName(i, "avif"))
	}
	return append(want, layout.CommentsFilename)
}

func TestExecuteTask_LeavesOnlyAVIFPages(t *testing.T) {
	requireEncoder(t)
	scratch := t.TempDir()
	task := Task{Number: "1", URL: "https://example.com/m-chap-1", Folder: "chap-1", Kind: Both}
	f := &fakeFetcher{chapterHTML: chapterHTML(t), imageBytes: testJPEG(t)}
	opts := Opts{Site: &sourcesite.Site{Fetcher: f}, Fetcher: f}

	fetched := false
	missing, err := executeTask(context.Background(), task, scratch, opts, func() { fetched = true })
	if err != nil {
		t.Fatal(err)
	}
	if !fetched {
		t.Fatal("fetchDone was not called")
	}
	if missing != 0 {
		t.Fatalf("missing = %d, want 0", missing)
	}
	assertOnlyAVIF(t, filepath.Join(scratch, "chap-1"), wantChapter())
}

func TestExecuteTask_UnreadableImageBecomesNotice(t *testing.T) {
	requireEncoder(t)
	scratch := t.TempDir()
	task := Task{Number: "1", URL: "https://example.com/m-chap-1", Folder: "chap-1", Kind: Both}
	// A 200 response with an HTML body under a .jpg URL, for pages 1 and 3.
	html := []byte("<html>error</html>")
	f := &fakeFetcher{
		chapterHTML: chapterHTML(t),
		imageBytes:  testJPEG(t),
		imageBodies: map[string][]byte{"/0.jpg": html, "/2.jpg": html},
	}
	opts := Opts{Site: &sourcesite.Site{Fetcher: f}, Fetcher: f}

	missing, err := executeTask(context.Background(), task, scratch, opts, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if missing != 2 {
		t.Fatalf("missing = %d, want 2", missing)
	}
	assertOnlyAVIF(t, filepath.Join(scratch, "chap-1"), wantChapter())
}

func TestExecuteTask_EveryImageUnreadableFails(t *testing.T) {
	requireEncoder(t)
	scratch := t.TempDir()
	task := Task{Number: "1", URL: "https://example.com/m-chap-1", Folder: "chap-1", Kind: Both}
	f := &fakeFetcher{chapterHTML: chapterHTML(t), imageBytes: []byte("<html>error</html>")}
	opts := Opts{Site: &sourcesite.Site{Fetcher: f}, Fetcher: f}

	if _, err := executeTask(context.Background(), task, scratch, opts, func() {}); err == nil {
		t.Fatal("want an error when no image in the chapter is readable")
	}
	if _, err := os.Stat(filepath.Join(scratch, "chap-1", ".ok")); !os.IsNotExist(err) {
		t.Fatalf(".ok must not be written; stat err = %v", err)
	}
}

func TestRunResult_ConvertsLeftoverScratchChapter(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	chs := []site.Chapter{{Number: "1", URL: "https://example.com/m-chap-1"}}
	folder := layout.Folder("", "1", layout.Width(chs))

	// A chapter an older binary finished but never staged.
	chDir := filepath.Join(root, ".m.scratch", folder)
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chDir, "001.png"), testPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chDir, ".ok"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	opts := Opts{
		Mode:        SyncManga,
		MangaURL:    "https://example.com/m",
		Root:        root,
		Name:        "m",
		Concurrency: 1,
		Site:        &fakeSite{chs: chs},
		Fetcher:     &fakeFetcher{chapterHTML: chapterHTML(t), imageBytes: testJPEG(t)},
	}
	if _, err := RunResult(context.Background(), opts); err != nil {
		t.Fatal(err)
	}

	zr, err := zip.OpenReader(filepath.Join(root, "m.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	want := folder + "/001.avif"
	if strings.Join(names, ",") != want {
		t.Fatalf("archive entries = %v, want [%s]", names, want)
	}
}

// A leftover .ok chapter that cannot be converted (here two pages share
// a stem) is logged and its scratch folder removed before this run
// downloads anything. When the site lists that chapter, this run
// downloads it again; it is staged and counted honestly, and the rest
// of the run is staged too.
func TestRunResult_UnconvertibleLeftoverIsDownloadedAgain(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	chs := []site.Chapter{
		{Number: "1", URL: "https://example.com/m-chap-1"},
		{Number: "7", URL: "https://example.com/m-chap-7"},
	}
	width := layout.Width(chs)
	folder := layout.Folder("", "1", width)
	leftover := layout.Folder("", "7", width)

	chDir := filepath.Join(root, ".m.scratch", leftover)
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"001.png": testPNG(t), "001.jpg": testJPEG(t), ".ok": nil} {
		if err := os.WriteFile(filepath.Join(chDir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var logs bytes.Buffer
	opts := Opts{
		Mode:        SyncManga,
		MangaURL:    "https://example.com/m",
		Root:        root,
		Name:        "m",
		Concurrency: 1,
		Site:        &fakeSite{chs: chs},
		Fetcher:     &fakeFetcher{chapterHTML: chapterHTML(t), imageBytes: testJPEG(t)},
		NoComments:  true,
		Logger:      log.New(&logs, "", 0),
	}
	res, err := RunResult(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunResult: %v\n%s", err, logs.String())
	}
	if res.NewChapters != 2 || res.Failed != 0 {
		t.Fatalf("result = %+v, want NewChapters 2, Failed 0", res)
	}
	names := archiveNames(t, filepath.Join(root, "m.cbz"))
	sort.Strings(names)
	if got, want := strings.Join(names, ","), folder+"/001.avif,"+leftover+"/001.avif"; got != want {
		t.Fatalf("archive entries = %s, want %s", got, want)
	}
	if !strings.Contains(logs.String(), leftover) {
		t.Errorf("log does not name the leftover chapter %s:\n%s", leftover, logs.String())
	}
}

// A leftover that fails for a filesystem reason (here its folder cannot
// be listed) fails the run visibly and is never deleted.
func TestRunResult_LeftoverIOErrorFailsAndKeepsFolder(t *testing.T) {
	requireEncoder(t)
	root := t.TempDir()
	chs := []site.Chapter{{Number: "1", URL: "https://example.com/m-chap-1"}}
	leftover := layout.Folder("", "7", layout.Width(chs))
	chDir := filepath.Join(root, ".m.scratch", leftover)
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chDir, ".ok"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Write and search but no read: .ok can be found, the pages cannot
	// be listed.
	if err := os.Chmod(chDir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(chDir, 0o755) })
	if _, err := os.ReadDir(chDir); err == nil {
		t.Skip("folder still readable (running as root?)")
	}

	opts := Opts{
		Mode: SyncManga, MangaURL: "https://example.com/m", Root: root, Name: "m",
		Concurrency: 1, Site: &fakeSite{chs: chs},
		Fetcher:    &fakeFetcher{chapterHTML: chapterHTML(t), imageBytes: testJPEG(t)},
		NoComments: true,
	}
	if _, err := RunResult(context.Background(), opts); err == nil {
		t.Fatal("want the run to fail on a filesystem error")
	}
	if _, err := os.Stat(filepath.Join(chDir, ".ok")); err != nil {
		t.Fatalf("leftover was touched: %v", err)
	}
}
