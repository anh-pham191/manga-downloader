package pipeline

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/url"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

const policyPage = "https://sample.example.com/truyen/sample-manga"

// hostedSite lists one chapter on the page host whose three images are
// at imgs.
type hostedSite struct{ imgs []string }

func (s hostedSite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	return []site.Chapter{{Number: "1", URL: policyPage + "/chap-1"}}, nil
}
func (s hostedSite) ChapterImages(_ context.Context, c site.Chapter) ([]site.ImageRef, error) {
	var refs []site.ImageRef
	for _, u := range s.imgs {
		refs = append(refs, site.ImageRef{URL: u, Referer: c.URL})
	}
	return refs, nil
}
func (s hostedSite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

// hostFetcher serves image bytes, except that every URL in forbid
// answers as the real fetcher reports a 403.
type hostFetcher struct {
	image  []byte
	forbid map[string]bool
}

func (f hostFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	if f.forbid[req.URL] {
		return nil, fetcher.ErrCloudflareExpired
	}
	return &fetcher.Response{Body: f.image, ContentType: "image/jpeg"}, nil
}
func (f hostFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}

// policyRun runs one chapter whose images are imgs, with forbidden
// answering 403, under policy.
func policyRun(t *testing.T, policy siteresolve.ForbiddenPolicy, imgs []string, forbidden string) (Result, error, string) {
	t.Helper()
	var logs bytes.Buffer
	res, err := RunResult(context.Background(), Opts{
		Mode: SyncManga, MangaURL: policyPage, Root: t.TempDir(), Name: "m", Concurrency: 1,
		Site:       hostedSite{imgs: imgs},
		Fetcher:    hostFetcher{image: testJPEG(t), forbid: map[string]bool{forbidden: true}},
		NoComments: true,
		Forbidden:  policy,
		Logger:     log.New(&logs, "", 0),
	})
	return res, err, logs.String()
}

func cdnImages(host string) []string {
	return []string{"https://" + host + "/s/1.jpg", "https://" + host + "/s/2.jpg", "https://" + host + "/s/3.jpg"}
}

// On a comicservice site a 403 from the page host's registrable domain
// is its token expiring; a 403 from the image CDN is a per-image refusal.
func TestForbidden_PageHostPolicy(t *testing.T) {
	requireEncoder(t)
	t.Run("CDN 403 is a placeholder", func(t *testing.T) {
		imgs := cdnImages("img.example.net")
		res, err, logs := policyRun(t, siteresolve.ForbiddenPageHost, imgs, imgs[1])
		if err != nil {
			t.Fatalf("RunResult: %v\n%s", err, logs)
		}
		if res.NewChapters != 1 || res.Failed != 0 || res.MissingImages != 1 {
			t.Fatalf("result = %+v, want NewChapters 1, Failed 0, MissingImages 1", res)
		}
	})
	t.Run("page host 403 is expiry", func(t *testing.T) {
		imgs := cdnImages("www.example.com")
		res, err, logs := policyRun(t, siteresolve.ForbiddenPageHost, imgs, imgs[1])
		if !errors.Is(err, fetcher.ErrCloudflareExpired) && !bytes.Contains([]byte(logs), []byte(fetcher.ErrCloudflareExpired.Error())) {
			t.Fatalf("err = %v, want token expiry\n%s", err, logs)
		}
		if err == nil || res.Failed != 1 || res.NewChapters != 0 {
			t.Fatalf("result = %+v, err %v; want the chapter failed", res, err)
		}
	})
	t.Run("chapter list 403 is expiry", func(t *testing.T) {
		var logs bytes.Buffer
		_, err := RunResult(context.Background(), Opts{
			Mode: SyncManga, MangaURL: policyPage, Root: t.TempDir(), Name: "m", Concurrency: 1,
			Site: listErrSite{err: fetcher.ErrCloudflareExpired}, Fetcher: nopFetcher{},
			NoComments: true, Forbidden: siteresolve.ForbiddenPageHost, Logger: log.New(&logs, "", 0),
		})
		if !errors.Is(err, fetcher.ErrCloudflareExpired) || errors.Is(err, fetcher.ErrSiteRefused) {
			t.Fatalf("err = %v, want ErrCloudflareExpired", err)
		}
	})
}

// The source serves its images from another registrable domain than its
// pages, and a 403 there is still its token expiring: the chapter fails.
func TestForbidden_SourceImageHostStillExpiry(t *testing.T) {
	requireEncoder(t)
	imgs := cdnImages("cdn.example.org")
	res, err, logs := policyRun(t, siteresolve.ForbiddenExpiry, imgs, imgs[1])
	if err == nil || res.Failed != 1 || res.NewChapters != 0 || res.MissingImages != 0 {
		t.Fatalf("result = %+v, err %v; want the chapter failed\n%s", res, err, logs)
	}
	if !bytes.Contains([]byte(logs), []byte(fetcher.ErrCloudflareExpired.Error())) {
		t.Errorf("log does not report token expiry:\n%s", logs)
	}
}

// On a Madara site every 403, page host included, is a refusal.
func TestForbidden_MadaraRefusal(t *testing.T) {
	requireEncoder(t)
	imgs := cdnImages("www.example.com")
	res, err, logs := policyRun(t, siteresolve.ForbiddenRefusal, imgs, imgs[1])
	if err != nil {
		t.Fatalf("RunResult: %v\n%s", err, logs)
	}
	if res.NewChapters != 1 || res.MissingImages != 1 {
		t.Fatalf("result = %+v, want the refused image as a placeholder", res)
	}
	var l bytes.Buffer
	_, err = RunResult(context.Background(), Opts{
		Mode: SyncManga, MangaURL: policyPage, Root: t.TempDir(), Name: "m", Concurrency: 1,
		Site: listErrSite{err: fetcher.ErrCloudflareExpired}, Fetcher: nopFetcher{},
		NoComments: true, Forbidden: siteresolve.ForbiddenRefusal, Logger: log.New(&l, "", 0),
	})
	if !errors.Is(err, fetcher.ErrSiteRefused) || errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatalf("list err = %v, want ErrSiteRefused", err)
	}
}
