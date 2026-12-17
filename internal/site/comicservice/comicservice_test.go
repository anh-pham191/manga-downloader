package comicservice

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

	"github.com/PuerkitoBio/goquery"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/site"
)

const (
	mangaURL = "https://example.com/truyen-tranh/sample-manga"
	listURL  = "https://example.com/Comic/Services/ComicService.asmx/ChapterList?slug=sample-manga"
	chap5URL = "https://example.com/truyen-tranh/sample-manga/chuong-5"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// fakeFetcher answers each GET from bodies by URL and records every call.
type fakeFetcher struct {
	bodies map[string][]byte
	err    error
	gets   []fetcher.Request
	posts  int
}

func (f *fakeFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.gets = append(f.gets, req)
	if f.err != nil {
		return nil, f.err
	}
	body, ok := f.bodies[req.URL]
	if !ok {
		return nil, fmt.Errorf("fake fetcher: no body for %s", req.URL)
	}
	return &fetcher.Response{Body: body, ContentType: "text/html"}, nil
}

func (f *fakeFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	f.posts++
	return nil, errors.New("fake fetcher: unexpected POST")
}

// listFolders runs ListChapters over a chapter-list fixture and returns
// the chapters, each one's layout folder, and the log.
func listFolders(t *testing.T, fixture string) ([]site.Chapter, []string, string) {
	t.Helper()
	var logs bytes.Buffer
	s := &Site{Fetcher: &fakeFetcher{bodies: map[string][]byte{listURL: loadFixture(t, fixture)}}, Logger: log.New(&logs, "", 0)}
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

func chapterURL(raw string) string {
	return "https://example.com/truyen-tranh/sample-manga/chuong-" + raw
}

// chapter_num arrives as a JSON number in practice, but strings, text,
// null and duplicates must never drop or overwrite a chapter silently.
func TestListChapters_Numbers(t *testing.T) {
	t.Run("mixed", func(t *testing.T) {
		chapters, folders, logs := listFolders(t, "chapters-mixed.json")
		want := []struct{ number, folder, url, title string }{
			{"0.1", "chap-0000-1", chapterURL("extra"), "Extra"},
			{"1", "chap-0001", chapterURL("1"), "Chapter 1"},
			{"11", "chap-0011", chapterURL("11"), "Chapter 11"},
			{"12", "chap-0012", chapterURL("12"), "Chapter 12"},
			{"12.5", "chap-0012-5", chapterURL("12.50"), "Chapter 12.5"},
			{"13", "chap-0013", chapterURL("13"), "Chapter 13"},
		}
		if len(chapters) != len(want) {
			t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(want), chapters)
		}
		for i, w := range want {
			c := chapters[i]
			if c.Number != w.number || folders[i] != w.folder || c.URL != w.url || c.Title != w.title {
				t.Errorf("chapter %d = %s %s %s %q, want %s %s %s %q", i, c.Number, folders[i], c.URL, c.Title, w.number, w.folder, w.url, w.title)
			}
		}
		for _, line := range []string{
			"numbered by position: " + chapterURL("extra") + " -> 0.1",
			"skipped chapter " + chapterURL("11.0") + ": number 11 is already taken by " + chapterURL("11"),
			`skipped chapter "Notice" (id 202): the chapter list gives no chapter number to build its URL from`,
		} {
			if !strings.Contains(logs, line) {
				t.Errorf("log lacks %q:\n%s", line, logs)
			}
		}
		// Every entry is either a chapter or a logged skip.
		const entries = 8
		if skipped := strings.Count(logs, "skipped chapter "); len(chapters)+skipped != entries {
			t.Errorf("%d chapters + %d logged skips, want %d entries:\n%s", len(chapters), skipped, entries, logs)
		}
	})

	t.Run("decimals", func(t *testing.T) {
		chapters, folders, logs := listFolders(t, "chapters-decimal.json")
		want := []struct{ number, folder string }{
			{"1193", "chap-1193"},
			{"1193.1", "chap-1193-1"},
			{"1194", "chap-1194"},
			{"1194.1", "chap-1194-1"},
			{"1195", "chap-1195"},
			{"1196", "chap-1196"},
			{"1197", "chap-1197"},
		}
		if len(chapters) != len(want) {
			t.Fatalf("got %d chapters, want %d: %#v", len(chapters), len(want), chapters)
		}
		for i, w := range want {
			if chapters[i].Number != w.number || folders[i] != w.folder || chapters[i].URL != chapterURL(w.number) {
				t.Errorf("chapter %d = %s %s %s, want %s %s %s", i, chapters[i].Number, folders[i], chapters[i].URL, w.number, w.folder, chapterURL(w.number))
			}
		}
		if logs != "" {
			t.Errorf("want no log lines, got:\n%s", logs)
		}
	})

	t.Run("real list", func(t *testing.T) {
		chapters, _, logs := listFolders(t, "chapters.json")
		if len(chapters) != 99 {
			t.Fatalf("got %d chapters, want 99", len(chapters))
		}
		for i, c := range chapters {
			if want := fmt.Sprint(i + 1); c.Number != want || c.URL != chapterURL(want) {
				t.Errorf("chapter %d = %s %s, want %s %s", i, c.Number, c.URL, want, chapterURL(want))
			}
		}
		if logs != "" {
			t.Errorf("want no log lines, got:\n%s", logs)
		}
	})
}

func TestListChapters_GetsServiceEndpoint(t *testing.T) {
	for _, in := range []string{mangaURL, mangaURL + "/", mangaURL + "?ref=home#top"} {
		t.Run(in, func(t *testing.T) {
			ff := &fakeFetcher{bodies: map[string][]byte{listURL: loadFixture(t, "chapters.json")}}
			s := &Site{Fetcher: ff}
			if _, err := s.ListChapters(context.Background(), in); err != nil {
				t.Fatalf("ListChapters: %v", err)
			}
			if ff.posts != 0 || len(ff.gets) != 1 {
				t.Fatalf("made %d GETs and %d POSTs, want one GET", len(ff.gets), ff.posts)
			}
			if got := ff.gets[0]; got.URL != listURL || got.Referer != in {
				t.Errorf("GET %q referer %q, want %q referer %q", got.URL, got.Referer, listURL, in)
			}
		})
	}
}

func TestListChapters_Errors(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"empty list", `{"data":[]}`},
		{"not json", `<html>challenge</html>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Site{Fetcher: &fakeFetcher{bodies: map[string][]byte{listURL: []byte(tc.body)}}}
			if _, err := s.ListChapters(context.Background(), mangaURL); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	t.Run("fetch error keeps its cause", func(t *testing.T) {
		s := &Site{Fetcher: &fakeFetcher{err: fetcher.ErrCloudflareExpired}}
		_, err := s.ListChapters(context.Background(), mangaURL)
		if !errors.Is(err, fetcher.ErrCloudflareExpired) {
			t.Fatalf("err = %v, want it to wrap ErrCloudflareExpired", err)
		}
	})
	t.Run("not a title URL", func(t *testing.T) {
		ff := &fakeFetcher{}
		s := &Site{Fetcher: ff}
		if _, err := s.ListChapters(context.Background(), "https://example.com/other/sample-manga"); err == nil {
			t.Fatal("want an error")
		}
		if len(ff.gets) != 0 {
			t.Error("made a request for a URL with no slug")
		}
	})
}

// The title page links only the newest chapters (the site paginates the
// rest), so every link it does hold must be a URL the list builds.
func TestListChapters_URLsMatchTitlePage(t *testing.T) {
	chapters, _, _ := listFolders(t, "chapters.json")
	built := map[string]bool{}
	for _, c := range chapters {
		built[c.URL] = true
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(loadFixture(t, "title.html")))
	if err != nil {
		t.Fatalf("parse title.html: %v", err)
	}
	base, _ := url.Parse(mangaURL)
	links := doc.Find("#nt_listchapter a[href]")
	if links.Length() < 20 {
		t.Fatalf("title.html has %d chapter links, want at least 20", links.Length())
	}
	links.Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		ref, err := url.Parse(href)
		if err != nil {
			t.Errorf("bad href %q: %v", href, err)
			return
		}
		if abs := base.ResolveReference(ref).String(); !built[abs] {
			t.Errorf("title page links %s, which the chapter list does not build", abs)
		}
	})
}

func TestChapterImages_DataSrcOrder(t *testing.T) {
	t.Run("real page", func(t *testing.T) {
		ff := &fakeFetcher{bodies: map[string][]byte{chap5URL: loadFixture(t, "chapter.html")}}
		s := &Site{Fetcher: ff}
		refs, err := s.ChapterImages(context.Background(), site.Chapter{Number: "5", URL: chap5URL})
		if err != nil {
			t.Fatalf("ChapterImages: %v", err)
		}
		if len(refs) != 20 {
			t.Fatalf("got %d refs, want 20 (the banner is not a page)", len(refs))
		}
		for i, r := range refs {
			want := site.ImageRef{URL: fmt.Sprintf("https://img.example.net/comics/sample-manga/5/%d.jpg", i), Referer: "https://example.com/", Kind: site.KindImage}
			if r != want {
				t.Errorf("ref %d = %#v, want %#v", i, r, want)
			}
		}
		if len(ff.gets) != 1 || ff.gets[0].URL != chap5URL {
			t.Errorf("GETs = %#v, want one of the chapter URL", ff.gets)
		}
	})

	t.Run("attribute order and alt matching", func(t *testing.T) {
		// The fourth alt is written decomposed (NFD), as some pages are.
		html := `<html><body><div class="reading-detail">
<div class="page-chapter"><img alt="Banner" data-src="https://example.com/banner.webp"></div>
<div class="page-chapter"><img alt="Sample Manga chương 5 ảnh số 1" data-src="https://img.example.net/a.jpg" data-sv1="https://img.example.net/a-sv1.jpg" src="https://img.example.net/a-src.jpg"></div>
<div class="page-chapter"><img alt="Sample Manga chương 5 ảnh số 2" data-src="data:image/gif;base64,R0lGOD" data-sv1="https://img.example.net/b-sv1.jpg" src="https://img.example.net/b-src.jpg"></div>
<div class="page-chapter"><img alt="Sample Manga chương 5 ảnh số 3" data-src=" " src="https://img.example.net/c-src.jpg"></div>
<div class="page-chapter"><img alt="Sample Manga chương 5 a` + "\u0309" + `nh so` + "\u0302\u0301" + ` 4" data-src="/comics/d.jpg"></div>
</div><img alt="Sample Manga ảnh số 9" data-src="https://img.example.net/outside.jpg"></body></html>`
		refs, err := ParseChapterImages([]byte(html), chap5URL)
		if err != nil {
			t.Fatalf("ParseChapterImages: %v", err)
		}
		want := []string{
			"https://img.example.net/a.jpg",
			"https://img.example.net/b-sv1.jpg",
			"https://img.example.net/c-src.jpg",
			"https://example.com/comics/d.jpg",
		}
		if len(refs) != len(want) {
			t.Fatalf("got %d refs, want %d: %#v", len(refs), len(want), refs)
		}
		for i, w := range want {
			if refs[i].URL != w || refs[i].Referer != "https://example.com/" {
				t.Errorf("ref %d = %#v, want URL %s with referer https://example.com/", i, refs[i], w)
			}
		}
	})
}

func TestChapterImages_EmptyIsErrEmptyChapter(t *testing.T) {
	html := `<html><body><div class="reading-detail box_doc">
<div class="page-chapter"><img alt="Banner" data-src="https://example.com/banner.webp"></div>
<p>This chapter is on its way.</p></div></body></html>`
	_, err := ParseChapterImages([]byte(html), chap5URL)
	if !errors.Is(err, site.ErrEmptyChapter) {
		t.Fatalf("err = %v, want ErrEmptyChapter", err)
	}
	if !strings.Contains(err.Error(), chap5URL) {
		t.Errorf("error %q does not name the chapter", err)
	}
}

func TestChapterImages_NoReadingDetailIsSelectorError(t *testing.T) {
	cases := map[string][]byte{
		"challenge page": loadFixture(t, "challenge.html"),
		"page images with no usable URL": []byte(`<div class="reading-detail">
<img alt="Sample Manga ảnh số 1" data-src="data:image/gif;base64,R0lGOD"><img alt="Sample Manga ảnh số 2"></div>`),
		// The site rewords its alt text: page images (they carry the CDN
		// mirrors in data-sv1) must not read as an empty chapter.
		"page images with reworded alt": []byte(`<div class="reading-detail">
<div class="page-chapter"><img alt="Banner" data-src="https://example.com/banner.webp"></div>
<img alt="Sample Manga chapter 5 page 1" data-src="https://img.example.net/5/0.jpg" data-sv1="https://img.example.net/5/0.jpg">
<img alt="Sample Manga chapter 5 page 2" data-src="https://img.example.net/5/1.jpg" data-sv1="https://img.example.net/5/1.jpg"></div>`),
	}
	for name, html := range cases {
		t.Run(name, func(t *testing.T) {
			refs, err := ParseChapterImages(html, chap5URL)
			if err == nil {
				t.Fatalf("want an error, got refs %#v", refs)
			}
			if errors.Is(err, site.ErrEmptyChapter) {
				t.Errorf("err = %v, must not read as an empty chapter", err)
			}
			if !strings.Contains(err.Error(), chap5URL) || !strings.Contains(err.Error(), "selectors may need updating") {
				t.Errorf("error %q must name the chapter and say selectors may need updating", err)
			}
		})
	}
}

// The chapter list's image_num is checked against the page; a mismatch
// is a warning, never a failure.
func TestChapterImages_CountMismatchLogged(t *testing.T) {
	chap99URL := chapterURL("99")
	bodies := map[string][]byte{
		listURL:   loadFixture(t, "chapters.json"),
		chap5URL:  loadFixture(t, "chapter.html"),
		chap99URL: loadFixture(t, "chapter.html"), // 20 images; the list says 23
	}

	var logs bytes.Buffer
	s := &Site{Fetcher: &fakeFetcher{bodies: bodies}, Logger: log.New(&logs, "", 0)}
	if _, err := s.ListChapters(context.Background(), mangaURL); err != nil {
		t.Fatalf("ListChapters: %v", err)
	}
	for _, u := range []string{chap5URL, chap99URL} {
		if refs, err := s.ChapterImages(context.Background(), site.Chapter{URL: u}); err != nil || len(refs) != 20 {
			t.Fatalf("ChapterImages(%s) = %d refs, %v; want 20 refs", u, len(refs), err)
		}
	}
	want := "warning: " + chap99URL + ": page has 20 images, chapter list says 23"
	if !strings.Contains(logs.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, logs.String())
	}
	if strings.Contains(logs.String(), chap5URL+":") {
		t.Errorf("chapter 5 matches its count and must not be warned about:\n%s", logs.String())
	}

	// A nil Logger is allowed.
	quiet := &Site{Fetcher: &fakeFetcher{bodies: bodies}}
	if _, err := quiet.ListChapters(context.Background(), mangaURL); err != nil {
		t.Fatalf("ListChapters: %v", err)
	}
	if _, err := quiet.ChapterImages(context.Background(), site.Chapter{URL: chap99URL}); err != nil {
		t.Fatalf("ChapterImages with nil Logger: %v", err)
	}
}

// A chapter the list says has images but whose page shows none is a
// selector problem, not an empty chapter, so a run never succeeds by
// skipping every chapter.
func TestChapterImages_EmptyButListedIsSelectorError(t *testing.T) {
	empty := []byte(`<div class="reading-detail"><p>Nothing here.</p></div>`)
	s := &Site{Fetcher: &fakeFetcher{bodies: map[string][]byte{
		listURL:  loadFixture(t, "chapters.json"),
		chap5URL: empty,
	}}}
	if _, err := s.ListChapters(context.Background(), mangaURL); err != nil {
		t.Fatalf("ListChapters: %v", err)
	}
	_, err := s.ChapterImages(context.Background(), site.Chapter{URL: chap5URL})
	if err == nil || errors.Is(err, site.ErrEmptyChapter) {
		t.Fatalf("err = %v, want a selector error, not ErrEmptyChapter", err)
	}
	if !strings.Contains(err.Error(), chap5URL) || !strings.Contains(err.Error(), "selectors may need updating") {
		t.Errorf("error %q must name the chapter and say selectors may need updating", err)
	}

	// Without a listed count the same page is an empty chapter.
	unlisted := &Site{Fetcher: &fakeFetcher{bodies: map[string][]byte{chap5URL: empty}}}
	if _, err := unlisted.ChapterImages(context.Background(), site.Chapter{URL: chap5URL}); !errors.Is(err, site.ErrEmptyChapter) {
		t.Errorf("unlisted chapter: err = %v, want ErrEmptyChapter", err)
	}
}

func TestChapterImages_FetchError(t *testing.T) {
	s := &Site{Fetcher: &fakeFetcher{err: fetcher.ErrCloudflareExpired}}
	_, err := s.ChapterImages(context.Background(), site.Chapter{URL: chap5URL})
	if !errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatalf("err = %v, want it to wrap ErrCloudflareExpired", err)
	}
}

func TestSlug(t *testing.T) {
	good := map[string]string{
		"https://example.com/truyen-tranh/sample-manga":                 "sample-manga",
		"https://example.com/truyen-tranh/sample-manga/":                "sample-manga",
		"https://example.com/truyen-tranh/sample-manga?ref=home#top":    "sample-manga",
		"https://example.com/truyen-tranh/sample-manga/chuong-5":        "sample-manga",
		"https://example.com/truyen-tranh/sample-manga-2/chuong-1194.1": "sample-manga-2",
	}
	for in, want := range good {
		got, err := Slug(in)
		if err != nil || got != want {
			t.Errorf("Slug(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"https://example.com/",
		"https://example.com/truyen-tranh/",
		"https://example.com/manga/sample-manga",
		"://bad",
	} {
		if got, err := Slug(in); err == nil {
			t.Errorf("Slug(%q) = %q, want an error", in, got)
		}
	}
}

func TestSearch_Unsupported(t *testing.T) {
	ff := &fakeFetcher{}
	s := &Site{Fetcher: ff}
	_, err := s.Search(context.Background(), mangaURL, "sample")
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v, want it to wrap errors.ErrUnsupported", err)
	}
	if len(ff.gets)+ff.posts != 0 {
		t.Error("Search made a network request")
	}
}
