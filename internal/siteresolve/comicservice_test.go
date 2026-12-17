package siteresolve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/site/comicservice"
)

func TestFor_ComicService(t *testing.T) {
	a, err := For(KindComicService, nopFetcher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := a.Site.(*comicservice.Site)
	if !ok || s.Fetcher == nil {
		t.Fatalf("Site = %T (%+v), want *comicservice.Site with a fetcher", a.Site, a.Site)
	}
	if a.Kind != KindComicService || !a.NoComments || a.Preflight != nil {
		t.Fatalf("adapter = %+v, want comicservice kind, no comments and no extra preflight", a)
	}
	// Its pages need the host's own cf_clearance, so a 403 from the page
	// host is the token expiring; its image CDN's 403 is a refusal.
	if a.Forbidden != ForbiddenPageHost {
		t.Fatalf("Forbidden = %v, want ForbiddenPageHost", a.Forbidden)
	}
	if Stored(KindComicService) != "comicservice" {
		t.Fatalf("Stored(comicservice) = %q", Stored(KindComicService))
	}
}

func TestDetect_ComicService(t *testing.T) {
	read := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, name := range []string{"title.html", "chapter.html"} {
		if got := Detect(read(t, filepath.Join("..", "site", "comicservice", "testdata", name))); got != KindComicService {
			t.Errorf("Detect(comicservice %s) = %q, want %q", name, got, KindComicService)
		}
	}

	others, err := filepath.Glob(filepath.Join("..", "site", "madara", "testdata", "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := filepath.Glob(filepath.Join("..", "site", "source", "testdata", "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(others) == 0 || len(sources) == 0 {
		t.Fatalf("fixtures missing: madara %d, source %d", len(others), len(sources))
	}
	for _, p := range append(others, sources...) {
		if got := Detect(read(t, p)); got == KindComicService {
			t.Errorf("Detect(%s) = comicservice, want another kind", p)
		}
	}
	if got := Detect([]byte(madaraPage)); got != KindMadara {
		t.Errorf("Detect(madara page) = %q, want madara", got)
	}
	if got := Detect(read(t, filepath.Join("..", "site", "source", "testdata", "manga.html"))); got != KindSource {
		t.Errorf("Detect(source manga page) = %q, want source", got)
	}
	if got := Detect([]byte(`<p>gOpts.comicId is a variable name</p>`)); got != KindSource {
		t.Errorf("Detect(text mention) = %q, want source", got)
	}
}

func TestResolve_Unknown403NamesHost(t *testing.T) {
	const u = "https://example.com/truyen-tranh/sample-manga"
	f := &pageFetcher{err: fmt.Errorf("get: %w", fetcher.ErrCloudflareExpired)}
	_, err := Resolve(context.Background(), f, nil, nil, "sample", u)
	if !errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatalf("err = %v, want it to wrap ErrCloudflareExpired", err)
	}
	for _, want := range []string{
		"example.com refused the request (403)",
		`set its token with "downloader set-token example.com <value>"`,
		"or register it with --kind",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to contain %q", err, want)
		}
	}

	other := errors.New("connection reset")
	_, err = Resolve(context.Background(), &pageFetcher{err: other}, nil, nil, "sample", u)
	if !errors.Is(err, other) || strings.Contains(err.Error(), "set-token") {
		t.Fatalf("err = %v, want the fetch error with no token hint", err)
	}
}
