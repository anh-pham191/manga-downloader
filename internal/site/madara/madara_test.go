package madara

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/site"
)

const mangaURL = "https://example.com/manga/sample-manga/"

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// fakeFetcher records every call and answers from a fixed body.
type fakeFetcher struct {
	body  []byte
	err   error
	gets  []fetcher.Request
	posts []fakePost
}

type fakePost struct {
	req  fetcher.Request
	form url.Values
}

func (f *fakeFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.gets = append(f.gets, req)
	if f.err != nil {
		return nil, f.err
	}
	return &fetcher.Response{Body: f.body, ContentType: "text/html"}, nil
}

func (f *fakeFetcher) Post(_ context.Context, req fetcher.Request, form url.Values) (*fetcher.Response, error) {
	f.posts = append(f.posts, fakePost{req: req, form: form})
	if f.err != nil {
		return nil, f.err
	}
	return &fetcher.Response{Body: f.body, ContentType: "text/html"}, nil
}

func TestListChapters(t *testing.T) {
	ff := &fakeFetcher{body: loadFixture(t, "chapters.html")}
	var logs bytes.Buffer
	s := &Site{Fetcher: ff, Logger: log.New(&logs, "", 0)}

	chapters, err := s.ListChapters(context.Background(), mangaURL)
	if err != nil {
		t.Fatalf("ListChapters: %v", err)
	}

	want := []site.Chapter{
		{Number: "0.1", Title: "Extra story", URL: "https://example.com/manga/sample-manga/extra-story/"},
		{Number: "1", Title: "Tap 1", URL: "https://example.com/manga/sample-manga/tap-1/"},
		{Number: "2", Title: "Tap 2", URL: "https://example.com/manga/sample-manga/tap-02"},
		{Number: "10", Title: "Tap 10", URL: "https://example.com/manga/sample-manga/tap-10/"},
		{Number: "12", Title: "Tap 12", URL: "https://example.com/manga/sample-manga/tap-12/?style=list"},
		{Number: "12.5", Title: "Tap 12.5", URL: "https://example.com/manga/sample-manga/tap-12-5/?style=list"},
	}
	if len(chapters) != len(want) {
		t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(want), chapters)
	}
	for i := range want {
		if chapters[i] != want[i] {
			t.Errorf("chapters[%d] = %#v, want %#v", i, chapters[i], want[i])
		}
	}

	out := logs.String()
	if !strings.Contains(out, "numbered by position: https://example.com/manga/sample-manga/extra-story/ -> 0.1") {
		t.Errorf("log does not mention the chapter numbered by position:\n%s", out)
	}
	if !strings.Contains(out, "chap-12") {
		t.Errorf("log does not mention the chapter whose number clashes:\n%s", out)
	}
}

// A slug may separate the fractional part with an underscore: tap-5_1
// is chapter 5.1, so it never collides with tap-1 and nothing is dropped.
func TestListChaptersUnderscoreFraction(t *testing.T) {
	chapters, folders, logs := listFolders(t, "chapters-underscore.html")
	want := []struct{ number, folder, slug string }{
		{"1", "chap-0001", "tap-1"},
		{"2", "chap-0002", "tap-2"},
		{"3", "chap-0003", "tap-3"},
		{"4", "chap-0004", "tap-4"},
		{"5", "chap-0005", "tap-5"},
		{"5.1", "chap-0005-1", "tap-5_1"},
		{"6", "chap-0006", "tap-6"},
	}
	if len(chapters) != len(want) {
		t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(want), chapters)
	}
	for i, w := range want {
		wantURL := "https://example.com/manga/sample-manga/" + w.slug + "/"
		if chapters[i].Number != w.number || folders[i] != w.folder || chapters[i].URL != wantURL {
			t.Errorf("chapter %d = %s %s %s, want %s %s %s", i, chapters[i].Number, folders[i], chapters[i].URL, w.number, w.folder, wantURL)
		}
	}
	if strings.Contains(logs, "skipped") || strings.Contains(logs, "numbered by position") {
		t.Errorf("no chapter should be dropped or numbered by position:\n%s", logs)
	}
}

// Two links with one number still keep the first (newest) and log the
// other, naming both.
func TestListChaptersLogsNumberClash(t *testing.T) {
	_, _, logs := listFolders(t, "chapters.html")
	line := "skipped chapter https://example.com/manga/sample-manga/chap-12/: number 12 is already taken by https://example.com/manga/sample-manga/tap-12/?style=list"
	if !strings.Contains(logs, line) {
		t.Errorf("log lacks %q:\n%s", line, logs)
	}
}

// listFolders runs ListChapters over fixture and returns each chapter's
// number, its layout folder, and the log.
func listFolders(t *testing.T, fixture string) ([]site.Chapter, []string, string) {
	t.Helper()
	var logs bytes.Buffer
	s := &Site{Fetcher: &fakeFetcher{body: loadFixture(t, fixture)}, Logger: log.New(&logs, "", 0)}
	chapters, err := s.ListChapters(context.Background(), mangaURL)
	if err != nil {
		t.Fatalf("ListChapters: %v", err)
	}
	width := layout.Width(chapters)
	var folders []string
	for _, c := range chapters {
		folders = append(folders, layout.Folder("", c.Number, width))
	}
	return chapters, folders, logs.String()
}

// A title whose slugs carry no numbers at all is numbered 1..N from
// the oldest (the AJAX list is newest first), never dropped.
func TestListChaptersAllNamedNumberedByPosition(t *testing.T) {
	chapters, folders, logs := listFolders(t, "chapters-all-named.html")
	wantURLs := []string{
		"https://example.com/manga/sample-manga/sample-manga-person-name-a/",
		"https://example.com/manga/sample-manga/sample-manga-person-name-b/",
		"https://example.com/manga/sample-manga/sample-manga-person-name-c/",
	}
	wantFolders := []string{"chap-0001", "chap-0002", "chap-0003"}
	if len(chapters) != len(wantURLs) {
		t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(wantURLs), chapters)
	}
	for i := range wantURLs {
		if chapters[i].URL != wantURLs[i] || folders[i] != wantFolders[i] {
			t.Errorf("chapter %d = %s in %s, want %s in %s", i, chapters[i].URL, folders[i], wantURLs[i], wantFolders[i])
		}
	}
	for i, u := range wantURLs {
		line := fmt.Sprintf("numbered by position: %s -> %d", u, i+1)
		if !strings.Contains(logs, line) {
			t.Errorf("log lacks %q:\n%s", line, logs)
		}
	}
}

// In a numbered title, each numberless chapter gets 0.K (K counted from
// the oldest), so it sorts before chapter 1 and never takes a number a
// later chapter will need.
func TestListChaptersNumberlessInNumberedTitle(t *testing.T) {
	chapters, folders, logs := listFolders(t, "chapters-mixed-named.html")
	want := []struct{ number, folder, url string }{
		{"0.1", "chap-0000-1", "https://example.com/manga/sample-manga/side-story/"},
		{"0.2", "chap-0000-2", "https://example.com/manga/sample-manga/bonus-art/"},
		{"1", "chap-0001", "https://example.com/manga/sample-manga/tap-1/"},
		{"2", "chap-0002", "https://example.com/manga/sample-manga/tap-2/"},
		{"3", "chap-0003", "https://example.com/manga/sample-manga/tap-3/"},
	}
	if len(chapters) != len(want) {
		t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(want), chapters)
	}
	for i, w := range want {
		if chapters[i].Number != w.number || folders[i] != w.folder || chapters[i].URL != w.url {
			t.Errorf("chapter %d = %s %s %s, want %s %s %s", i, chapters[i].Number, folders[i], chapters[i].URL, w.number, w.folder, w.url)
		}
	}
	for _, line := range []string{
		"numbered by position: https://example.com/manga/sample-manga/side-story/ -> 0.1",
		"numbered by position: https://example.com/manga/sample-manga/bonus-art/ -> 0.2",
	} {
		if !strings.Contains(logs, line) {
			t.Errorf("log lacks %q:\n%s", line, logs)
		}
	}
	if strings.Contains(logs, "tap-1/ ->") {
		t.Errorf("numbered chapters must not be logged as position-numbered:\n%s", logs)
	}
}

func TestListChaptersPostsToAjaxEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		mangaURL string
		wantPost string
	}{
		{"trailing slash", "https://example.com/manga/sample-manga/", "https://example.com/manga/sample-manga/ajax/chapters/"},
		{"no trailing slash", "https://example.com/manga/sample-manga", "https://example.com/manga/sample-manga/ajax/chapters/"},
		{"query and fragment", "https://example.com/manga/sample-manga/?ref=home#chapters", "https://example.com/manga/sample-manga/ajax/chapters/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ff := &fakeFetcher{body: loadFixture(t, "chapters.html")}
			s := &Site{Fetcher: ff}
			if _, err := s.ListChapters(context.Background(), tc.mangaURL); err != nil {
				t.Fatalf("ListChapters: %v", err)
			}
			if len(ff.gets) != 0 {
				t.Errorf("made %d GET requests, want none", len(ff.gets))
			}
			if len(ff.posts) != 1 {
				t.Fatalf("made %d POST requests, want 1", len(ff.posts))
			}
			p := ff.posts[0]
			if p.req.URL != tc.wantPost {
				t.Errorf("POST URL = %q, want %q", p.req.URL, tc.wantPost)
			}
			if p.req.Referer != tc.mangaURL {
				t.Errorf("POST Referer = %q, want the manga URL %q", p.req.Referer, tc.mangaURL)
			}
			if len(p.form) != 0 {
				t.Errorf("POST form = %v, want empty", p.form)
			}
		})
	}
}

func TestListChaptersErrors(t *testing.T) {
	t.Run("fetch error keeps its cause", func(t *testing.T) {
		s := &Site{Fetcher: &fakeFetcher{err: fetcher.ErrCloudflareExpired}}
		_, err := s.ListChapters(context.Background(), mangaURL)
		if !errors.Is(err, fetcher.ErrCloudflareExpired) {
			t.Fatalf("err = %v, want it to wrap ErrCloudflareExpired", err)
		}
	})
	t.Run("no chapters", func(t *testing.T) {
		s := &Site{Fetcher: &fakeFetcher{body: []byte(`<ul class="main"></ul>`)}}
		_, err := s.ListChapters(context.Background(), mangaURL)
		if err == nil {
			t.Fatal("want an error for an empty chapter list")
		}
	})
}

// Chapter numbers must use the dotted form layout expects, so a
// fractional chapter gets its own folder and never changes the width.
func TestChapterNumbersFitLayout(t *testing.T) {
	cases := []struct {
		href       string
		wantNumber string
		wantFolder string
	}{
		{"https://example.com/manga/sample-manga/tap-12-5/", "12.5", "chap-0012-5"},
		{"https://example.com/manga/sample-manga/tap-12.5/", "12.5", "chap-0012-5"},
		{"https://example.com/manga/sample-manga/tap-12/?style=paged", "12", "chap-0012"},
		{"https://example.com/manga/sample-manga/tap-007", "7", "chap-0007"},
		{"https://example.com/manga/sample-manga/chapter-3/#comments", "3", "chap-0003"},
		{"https://example.com/manga/sample-manga/tap-5_1/", "5.1", "chap-0005-1"},
	}
	for _, tc := range cases {
		got, ok := numberFromURL(tc.href)
		if !ok {
			t.Errorf("numberFromURL(%q) found no number", tc.href)
			continue
		}
		if got != tc.wantNumber {
			t.Errorf("numberFromURL(%q) = %q, want %q", tc.href, got, tc.wantNumber)
		}
		if folder := layout.Folder("", got, 4); folder != tc.wantFolder {
			t.Errorf("layout.Folder for %q = %q, want %q", tc.href, folder, tc.wantFolder)
		}
	}
	if w := layout.Width([]site.Chapter{{Number: "12.5"}, {Number: "9"}}); w != 4 {
		t.Errorf("layout.Width = %d, want 4", w)
	}

	for _, href := range []string{
		"https://example.com/manga/sample-manga/extra-story/",
		"https://example.com/manga/sample-manga/",
		"https://example.com/manga/sample-manga/tap-12-again/?n=3",
	} {
		if got, ok := numberFromURL(href); ok {
			t.Errorf("numberFromURL(%q) = %q, want no number", href, got)
		}
	}
}

func TestChapterImagesDrive(t *testing.T) {
	ff := &fakeFetcher{body: loadFixture(t, "chapter-drive.html")}
	s := &Site{Fetcher: ff}
	ch := site.Chapter{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/"}

	refs, err := s.ChapterImages(context.Background(), ch)
	if err != nil {
		t.Fatalf("ChapterImages: %v", err)
	}
	want := []site.ImageRef{{
		URL:     "https://drive.google.com/file/d/AbC123-_xyz/preview",
		Referer: ch.URL,
		Kind:    site.KindPDF,
	}}
	if len(refs) != len(want) || refs[0] != want[0] {
		t.Fatalf("refs = %#v, want %#v", refs, want)
	}
	if len(ff.gets) != 1 || ff.gets[0].URL != ch.URL {
		t.Errorf("GETs = %#v, want one GET of the chapter URL", ff.gets)
	}
}

func TestChapterImagesImages(t *testing.T) {
	ff := &fakeFetcher{body: loadFixture(t, "chapter-images.html")}
	s := &Site{Fetcher: ff}
	ch := site.Chapter{Number: "2", URL: "https://example.com/manga/sample-manga/tap-2/?style=list"}

	refs, err := s.ChapterImages(context.Background(), ch)
	if err != nil {
		t.Fatalf("ChapterImages: %v", err)
	}
	wantURLs := []string{
		"https://cdn.example.com/sample-manga/2/01.jpg",
		"https://cdn.example.com/sample-manga/2/02.webp",
		"https://example.com/wp-content/uploads/sample-manga/2/03.png",
	}
	if len(refs) != len(wantURLs) {
		t.Fatalf("got %d refs, want %d: %#v", len(refs), len(wantURLs), refs)
	}
	for i, w := range wantURLs {
		if refs[i].URL != w {
			t.Errorf("refs[%d].URL = %q, want %q", i, refs[i].URL, w)
		}
		if refs[i].Referer != ch.URL {
			t.Errorf("refs[%d].Referer = %q, want %q", i, refs[i].Referer, ch.URL)
		}
		if refs[i].Kind != site.KindImage {
			t.Errorf("refs[%d].Kind = %v, want KindImage", i, refs[i].Kind)
		}
	}
}

// Some Madara sites render pages as plain <img> tags in div.page-box
// wrappers, with no wp-manga-chapter-img class: every image inside
// div.reading-content is a page, in document order.
func TestChapterImagesPageBoxLayout(t *testing.T) {
	ff := &fakeFetcher{body: loadFixture(t, "chapter-pagebox.html")}
	s := &Site{Fetcher: ff}
	ch := site.Chapter{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/"}

	refs, err := s.ChapterImages(context.Background(), ch)
	if err != nil {
		t.Fatalf("ChapterImages: %v", err)
	}
	wantURLs := []string{
		"https://img.example.com/sample%20manga/tap%201.pdf/tap%201-001.webp",
		"https://img.example.com/sample%20manga/tap%201.pdf/tap%201-002.webp",
		"https://img.example.com/sample%20manga/tap%201.pdf/tap%201-003.webp",
		"https://example.com/uploads/sample%20manga/tap%201.pdf/tap%201-004.webp",
	}
	if len(refs) != len(wantURLs) {
		t.Fatalf("got %d refs, want %d: %#v", len(refs), len(wantURLs), refs)
	}
	for i, w := range wantURLs {
		if refs[i].URL != w {
			t.Errorf("refs[%d].URL = %q, want %q", i, refs[i].URL, w)
		}
		if refs[i].Referer != ch.URL {
			t.Errorf("refs[%d].Referer = %q, want %q", i, refs[i].Referer, ch.URL)
		}
		if refs[i].Kind != site.KindImage {
			t.Errorf("refs[%d].Kind = %v, want KindImage", i, refs[i].Kind)
		}
	}
}

func TestChapterImagesRejectsUnusablePages(t *testing.T) {
	for _, fixture := range []string{"chapter-mixed.html", "chapter-no-reading-content.html", "chapter-empty.html", "chapter-unread-lazy.html"} {
		t.Run(fixture, func(t *testing.T) {
			s := &Site{Fetcher: &fakeFetcher{body: loadFixture(t, fixture)}}
			ch := site.Chapter{Number: "3", URL: "https://example.com/manga/sample-manga/tap-3/"}
			refs, err := s.ChapterImages(context.Background(), ch)
			if err == nil {
				t.Fatalf("want an error, got refs %#v", refs)
			}
			if !strings.Contains(err.Error(), ch.URL) {
				t.Errorf("error %q does not name the chapter URL", err)
			}
			if errors.Is(err, site.ErrEmptyChapter) {
				t.Errorf("err = %v, must not read as an empty chapter", err)
			}
		})
	}
}

// A chapter page whose reading content holds no <img> and no <iframe>
// at all (only a line of text) is published but empty: ErrEmptyChapter,
// so the run skips it instead of failing.
func TestChapterImagesEmptyChapter(t *testing.T) {
	for _, fixture := range []string{"chapter-text-only.html"} {
		t.Run(fixture, func(t *testing.T) {
			s := &Site{Fetcher: &fakeFetcher{body: loadFixture(t, fixture)}}
			ch := site.Chapter{Number: "5.1", URL: "https://example.com/manga/sample-manga/tap-5_1/"}
			refs, err := s.ChapterImages(context.Background(), ch)
			if !errors.Is(err, site.ErrEmptyChapter) {
				t.Fatalf("err = %v, refs %#v; want ErrEmptyChapter", err, refs)
			}
			if !strings.Contains(err.Error(), ch.URL) {
				t.Errorf("error %q does not name the chapter URL", err)
			}
		})
	}
}

func TestChapterImagesFetchError(t *testing.T) {
	s := &Site{Fetcher: &fakeFetcher{err: fetcher.ErrCloudflareExpired}}
	_, err := s.ChapterImages(context.Background(), site.Chapter{URL: "https://example.com/manga/sample-manga/tap-1/"})
	if !errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatalf("err = %v, want it to wrap ErrCloudflareExpired", err)
	}
}

func TestSearchUnsupported(t *testing.T) {
	ff := &fakeFetcher{}
	s := &Site{Fetcher: ff}
	_, err := s.Search(context.Background(), mangaURL, "sample")
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v, want it to wrap errors.ErrUnsupported", err)
	}
	if len(ff.gets)+len(ff.posts) != 0 {
		t.Error("Search made a network request")
	}
}

func TestImageKindZeroValueIsImage(t *testing.T) {
	var ref site.ImageRef
	if ref.Kind != site.KindImage {
		t.Fatalf("zero ImageRef.Kind = %v, want KindImage", ref.Kind)
	}
	if site.KindPDF == site.KindImage {
		t.Fatal("KindPDF must differ from KindImage")
	}
}

// Image or iframe tags that give no usable page URL mean the selectors
// missed something, not that the chapter is empty: the error says so.
func TestChapterImagesUnreadTagsSaySelectors(t *testing.T) {
	for _, fixture := range []string{"chapter-empty.html", "chapter-unread-lazy.html"} {
		t.Run(fixture, func(t *testing.T) {
			s := &Site{Fetcher: &fakeFetcher{body: loadFixture(t, fixture)}}
			ch := site.Chapter{Number: "6", URL: "https://example.com/manga/sample-manga/tap-6/"}
			_, err := s.ChapterImages(context.Background(), ch)
			if err == nil || !strings.Contains(err.Error(), "selectors may need updating") {
				t.Fatalf("err = %v, want a selectors error", err)
			}
		})
	}
}

func TestChapterImagesDriveOnDocsHost(t *testing.T) {
	refs := chapterRefs(t, "chapter-drive-docs.html")
	want := site.ImageRef{URL: "https://docs.google.com/file/d/DocId_9-z/preview", Referer: testChapterURL, Kind: site.KindPDF}
	if len(refs) != 1 || refs[0] != want {
		t.Fatalf("refs = %#v, want %#v", refs, want)
	}
}

// Lazy-loaded Drive iframes carry the file in data-lazy-src or data-src
// behind an about:blank (or missing) src.
func TestChapterImagesLazyDriveIframes(t *testing.T) {
	refs := chapterRefs(t, "chapter-drive-lazy.html")
	want := []string{
		"https://drive.google.com/file/d/LazyOne/preview",
		"https://drive.google.com/file/d/LazyTwo/preview",
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %#v, want %d Drive refs", refs, len(want))
	}
	for i, w := range want {
		if refs[i].URL != w || refs[i].Kind != site.KindPDF {
			t.Errorf("refs[%d] = %#v, want PDF ref %s", i, refs[i], w)
		}
	}
}

// Images lazy-loaded through data-original, data-srcset or srcset give
// their page URL (the first candidate of a srcset).
func TestChapterImagesLazyImageAttrs(t *testing.T) {
	refs := chapterRefs(t, "chapter-lazy-attrs.html")
	want := []string{
		"https://cdn.example.com/sample-manga/4/01.jpg",
		"https://cdn.example.com/sample-manga/4/02.jpg",
		"https://cdn.example.com/sample-manga/4/03.jpg",
	}
	if len(refs) != len(want) {
		t.Fatalf("refs = %#v, want %d", refs, len(want))
	}
	for i, w := range want {
		if refs[i].URL != w || refs[i].Kind != site.KindImage {
			t.Errorf("refs[%d] = %#v, want image %s", i, refs[i], w)
		}
	}
}

const testChapterURL = "https://example.com/manga/sample-manga/tap-1/"

func chapterRefs(t *testing.T, fixture string) []site.ImageRef {
	t.Helper()
	s := &Site{Fetcher: &fakeFetcher{body: loadFixture(t, fixture)}}
	refs, err := s.ChapterImages(context.Background(), site.Chapter{Number: "1", URL: testChapterURL})
	if err != nil {
		t.Fatalf("ChapterImages(%s): %v", fixture, err)
	}
	return refs
}

// A position number never takes a number a slug already has: here
// tap-0-1 is chapter 0.1, so the oldest numberless chapter is 0.2.
func TestListChaptersPositionSkipsSlugNumbers(t *testing.T) {
	chapters, _, logs := listFolders(t, "chapters-position-clash.html")
	want := []struct{ number, url string }{
		{"0.1", "https://example.com/manga/sample-manga/tap-0-1/"},
		{"0.2", "https://example.com/manga/sample-manga/side-story/"},
		{"0.3", "https://example.com/manga/sample-manga/bonus-art/"},
		{"1", "https://example.com/manga/sample-manga/tap-1/"},
	}
	if len(chapters) != len(want) {
		t.Fatalf("got %d chapters, want %d: %#v\n%s", len(chapters), len(want), chapters, logs)
	}
	for i, w := range want {
		if chapters[i].Number != w.number || chapters[i].URL != w.url {
			t.Errorf("chapter %d = %s %s, want %s %s", i, chapters[i].Number, chapters[i].URL, w.number, w.url)
		}
	}
	if strings.Contains(logs, "already taken") {
		t.Errorf("no chapter may be dropped:\n%s", logs)
	}
}

// A non-Drive URL in one lazy attribute must not hide a Drive file in
// another: every attribute is checked for a Drive host.
func TestChapterImagesDriveInAnyIframeAttr(t *testing.T) {
	refs := chapterRefs(t, "chapter-drive-mixed-attrs.html")
	if len(refs) != 1 || refs[0].URL != "https://drive.google.com/file/d/RealFile/preview" || refs[0].Kind != site.KindPDF {
		t.Fatalf("refs = %#v, want the Drive file from src", refs)
	}
}
