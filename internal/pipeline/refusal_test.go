package pipeline

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// threeImageSite lists one chapter of three page images.
type threeImageSite struct{ chs []site.Chapter }

func (s *threeImageSite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	return s.chs, nil
}
func (s *threeImageSite) ChapterImages(_ context.Context, c site.Chapter) ([]site.ImageRef, error) {
	var refs []site.ImageRef
	for _, n := range []string{"1", "2", "3"} {
		refs = append(refs, site.ImageRef{URL: "https://cdn.example.com/sample-manga/" + n + ".jpg", Referer: c.URL})
	}
	return refs, nil
}
func (s *threeImageSite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

// forbidOneFetcher serves image bytes, except a 403 (as the real
// fetcher reports it) for the one URL in forbid.
type forbidOneFetcher struct {
	image  []byte
	forbid string
}

func (f *forbidOneFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	if req.URL == f.forbid {
		return nil, fetcher.ErrCloudflareExpired
	}
	return &fetcher.Response{Body: f.image, ContentType: "image/jpeg"}, nil
}
func (f *forbidOneFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}

func refusalOpts(t *testing.T, policy siteresolve.ForbiddenPolicy, logs *bytes.Buffer) (Opts, []site.Chapter) {
	chs := []site.Chapter{{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/"}}
	return Opts{
		Mode: SyncManga, MangaURL: "https://example.com/manga/sample-manga/", Root: t.TempDir(), Name: "m",
		Concurrency: 1, Site: &threeImageSite{chs: chs},
		Fetcher:    &forbidOneFetcher{image: testJPEG(t), forbid: "https://cdn.example.com/sample-manga/2.jpg"},
		NoComments: true,
		Forbidden:  policy,
		Logger:     log.New(logs, "", 0),
	}, chs
}

// On a site whose 403 is a refusal (not cookie expiry), one refused
// image is an ordinary miss: a placeholder, and the chapter succeeds.
func TestRunResult_RefusedImageIsPlaceholderWhenForbiddenRefusal(t *testing.T) {
	requireEncoder(t)
	var logs bytes.Buffer
	opts, chs := refusalOpts(t, siteresolve.ForbiddenRefusal, &logs)

	res, err := RunResult(context.Background(), opts)
	if err != nil {
		t.Fatalf("RunResult: %v\n%s", err, logs.String())
	}
	if res.NewChapters != 1 || res.Failed != 0 || res.MissingImages != 1 {
		t.Fatalf("result = %+v, want NewChapters 1, Failed 0, MissingImages 1", res)
	}
	folder := layout.Folder("", chs[0].Number, layout.Width(chs))
	names := strings.Join(archiveNames(t, filepath.Join(opts.Root, "m.cbz")), ",")
	for _, page := range []string{"001", "002", "003"} {
		if !strings.Contains(names, folder+"/"+page+".avif") {
			t.Errorf("archive lacks %s/%s.avif: %s", folder, page, names)
		}
	}
	if strings.Contains(logs.String(), "cf_clearance") || strings.Contains(logs.String(), "cloudflare") {
		t.Errorf("a refusal must not be reported as cookie expiry:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "refused") {
		t.Errorf("log does not say the site refused the image:\n%s", logs.String())
	}
}

// On the source site (the zero value) a 403 is still cookie expiry: the
// chapter fails and nothing is staged for it.
func TestRunResult_ForbiddenImageFailsChapterOnSource(t *testing.T) {
	requireEncoder(t)
	var logs bytes.Buffer
	opts, _ := refusalOpts(t, siteresolve.ForbiddenExpiry, &logs)

	res, err := RunResult(context.Background(), opts)
	if err == nil {
		t.Fatal("want the chapter to fail on a source-site 403")
	}
	if res.Failed != 1 || res.NewChapters != 0 {
		t.Fatalf("result = %+v, want Failed 1, NewChapters 0", res)
	}
	if !strings.Contains(logs.String(), fetcher.ErrCloudflareExpired.Error()) {
		t.Errorf("log does not report cookie expiry:\n%s", logs.String())
	}
}

// A chapter list refused on a ForbiddenRefusal site reads as
// ErrSiteRefused, never as cookie expiry.
func TestRunResult_RefusedListIsSiteRefused(t *testing.T) {
	var logs bytes.Buffer
	opts, _ := refusalOpts(t, siteresolve.ForbiddenRefusal, &logs)
	opts.Site = listErrSite{err: fetcher.ErrCloudflareExpired}
	_, err := RunResult(context.Background(), opts)
	if !errors.Is(err, fetcher.ErrSiteRefused) || errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatalf("err = %v, want ErrSiteRefused and not ErrCloudflareExpired", err)
	}
}

// listErrSite fails ListChapters with err, as a site adapter built on
// the run's fetcher does when that fetcher is refused.
type listErrSite struct{ err error }

func (s listErrSite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	return nil, s.err
}
func (s listErrSite) ChapterImages(context.Context, site.Chapter) ([]site.ImageRef, error) {
	return nil, s.err
}
func (s listErrSite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

// update-all hands each entry's Forbidden policy to its run.
func TestUpdateAll_PassesForbidden(t *testing.T) {
	reg := mixedReg(t)
	source := &scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}
	got := map[string]Opts{}
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve: byKind(source, func(e registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: siteresolve.Kind(e.Kind), Forbidden: siteresolve.ForbiddenRefusal}, nil
		}),
		Runner: func(_ context.Context, o Opts) (Result, error) {
			got[o.Name] = o
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["0-other"].Forbidden != siteresolve.ForbiddenRefusal {
		t.Error("other-kind entry ran without ForbiddenRefusal")
	}
	if got["A"].Forbidden != siteresolve.ForbiddenExpiry || got["B"].Forbidden != siteresolve.ForbiddenExpiry {
		t.Error("source entries must keep a 403 as cookie expiry")
	}
}
