package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site/madara"
)

const madaraMangaPage = `<html><body class="wp-manga-template-default single-wp-manga">
<script>var manga = {"manga_id":"1"};</script><h1>Sample Manga</h1></body></html>`

func TestRunSync_DetectsMadaraOnUnregisteredURL(t *testing.T) {
	useSyncFetcher(t, plainPageFetcher{body: madaraMangaPage})
	root := t.TempDir()
	var got pipeline.Opts
	exec := &SyncExecutor{
		Root: root, CookiesPath: t.TempDir() + "/cookies.json", RunState: &RunState{},
		runFn: func(_ context.Context, o pipeline.Opts) error { got = o; return nil },
	}
	seedCookieFile(t, exec.CookiesPath)
	const u = "https://example.com/manga/sample-manga/"
	if _, err := exec.Run(context.Background(), pipeline.SyncManga, SyncInput{URL: u}); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Site.(*madara.Site); !ok {
		t.Fatalf("Site = %T, want the Madara adapter", got.Site)
	}
	if !got.NoComments || got.Preflight == nil {
		t.Fatalf("Madara run must have no comments and a tools preflight: %+v", got)
	}
	reg, _ := registry.Load(root)
	if e, ok := reg.Get("sample-manga"); !ok || e.Kind != "madara" || e.URL != u {
		t.Fatalf("registry entry = %+v ok=%v, want kind madara", e, ok)
	}
}

func TestRunSync_DetectionFailureIsMapped(t *testing.T) {
	useSyncFetcher(t, failingFetcher{})
	exec := &SyncExecutor{
		Root: t.TempDir(), CookiesPath: t.TempDir() + "/cookies.json", RunState: &RunState{},
		runFn: func(context.Context, pipeline.Opts) error {
			t.Fatal("the pipeline must not run when the site kind is unknown")
			return nil
		},
	}
	seedCookieFile(t, exec.CookiesPath)
	_, err := exec.Run(context.Background(), pipeline.SyncManga, SyncInput{URL: "https://example.com/manga/sample-manga/"})
	var te *ToolError
	if !errors.As(err, &te) || te.Code != CodeCFTokenExpired {
		t.Fatalf("err = %v, want CF_TOKEN_EXPIRED", err)
	}
}

func TestMapError_ToolsMissing(t *testing.T) {
	te := MapError(fmt.Errorf("check tools: %w", pdfpages.ErrToolsMissing))
	if te.Code != CodeToolsMissing {
		t.Fatalf("code = %q, want %q", te.Code, CodeToolsMissing)
	}
	if !strings.Contains(te.Message, "brew install poppler") {
		t.Fatalf("message %q must give the install command", te.Message)
	}
}

func TestListManga_CommentlessKindHasNoMissingComments(t *testing.T) {
	root := t.TempDir()
	writeFakeArchive(t, root, "Sample.cbz", []string{"chap-0001/001.avif", "chap-0002/001.avif"})
	reg, _ := registry.Load(root)
	reg.Upsert("Sample", "https://example.com/manga/sample-manga/")
	reg.SetKind("Sample", "madara")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	insp, err := InspectManga(root, "Sample")
	if err != nil {
		t.Fatal(err)
	}
	if insp.Chapters != 2 || insp.MissingComments != 0 {
		t.Fatalf("entry = %+v, want 2 chapters and no missing comments", insp)
	}
}

// failingFetcher answers every request with a Cloudflare refusal.
type failingFetcher struct{}

func (failingFetcher) Get(context.Context, fetcher.Request) (*fetcher.Response, error) {
	return nil, fetcher.ErrCloudflareExpired
}
func (failingFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return nil, fetcher.ErrCloudflareExpired
}

func TestRunSync_MadaraAdapterGetsTheLogger(t *testing.T) {
	useSyncFetcher(t, plainPageFetcher{body: madaraMangaPage})
	logger := log.New(io.Discard, "", 0)
	var got pipeline.Opts
	exec := &SyncExecutor{
		Root: t.TempDir(), CookiesPath: t.TempDir() + "/cookies.json", RunState: &RunState{}, Logger: logger,
		runFn: func(_ context.Context, o pipeline.Opts) error { got = o; return nil },
	}
	seedCookieFile(t, exec.CookiesPath)
	if _, err := exec.Run(context.Background(), pipeline.SyncManga, SyncInput{URL: "https://example.com/manga/sample-manga/"}); err != nil {
		t.Fatal(err)
	}
	if m, ok := got.Site.(*madara.Site); !ok || m.Logger != logger {
		t.Fatalf("Site = %#v, want the Madara adapter with the executor's logger", got.Site)
	}
}
