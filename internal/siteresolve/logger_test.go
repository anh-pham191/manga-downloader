package siteresolve

import (
	"bytes"
	"context"
	"log"
	"net/url"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
)

// chapterListWithNote has one numbered chapter and one link with no
// number in its slug, which the Madara list parser numbers by position
// and logs.
const chapterListWithNote = `<ul>
<li class="wp-manga-chapter"><a href="https://example.com/manga/sample-manga/tap-1/">Tap 1</a></li>
<li class="wp-manga-chapter"><a href="https://example.com/manga/sample-manga/extra-story/">Extra story</a></li>
</ul>`

// siteFetcher answers GETs with the manga page and POSTs with the
// chapter list.
type siteFetcher struct{ page, list string }

func (f siteFetcher) Get(context.Context, fetcher.Request) (*fetcher.Response, error) {
	return &fetcher.Response{Body: []byte(f.page)}, nil
}

func (f siteFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{Body: []byte(f.list)}, nil
}

func TestResolve_ListNotesReachTheLogger(t *testing.T) {
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	f := siteFetcher{page: madaraPage, list: chapterListWithNote}
	const u = "https://example.com/manga/sample-manga/"

	a, err := Resolve(context.Background(), f, logger, nil, "sample", u)
	if err != nil || a.Kind != KindMadara {
		t.Fatalf("Resolve = %+v, %v; want madara", a, err)
	}
	if _, err := a.Site.ListChapters(context.Background(), u); err != nil {
		t.Fatalf("ListChapters: %v", err)
	}
	if !strings.Contains(logs.String(), "extra-story") {
		t.Fatalf("log = %q, want a line naming the numberless link", logs.String())
	}
}

func TestFor_NilLoggerIsSafe(t *testing.T) {
	a, err := For(KindMadara, siteFetcher{list: chapterListWithNote}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Site.ListChapters(context.Background(), "https://example.com/manga/sample-manga/"); err != nil {
		t.Fatal(err)
	}
}
