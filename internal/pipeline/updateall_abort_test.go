package pipeline

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// otherKindRun runs UpdateAll over mixedReg, where the other-kind entry
// ("0-other", first in order) fails with otherErr and both source
// entries succeed. extra names more entries of the other kind, on a
// host of their own. It returns the names that ran and the result.
func otherKindRun(t *testing.T, otherErr error, extra ...string) ([]string, UpdateAllResult, error) {
	t.Helper()
	reg := mixedReg(t)
	for _, n := range extra {
		reg.Upsert(n, "https://another.example/manga/"+n+"/")
		reg.SetKind(n, otherKind)
	}
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Fetcher: nopFetcher{},
		Resolve: byKind(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}, func(e registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: siteresolve.Kind(e.Kind)}, nil
		}),
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			if o.Name == "0-other" {
				return Result{}, otherErr
			}
			return Result{NewChapters: 1}, nil
		},
	})
	return ran, res, err
}

func TestUpdateAll_OtherKind403FailsThatEntryOnly(t *testing.T) {
	ran, res, err := otherKindRun(t, fmt.Errorf("list chapters: %w", fetcher.ErrCloudflareExpired))
	if err != nil {
		t.Fatalf("a 403 on a site the cookie is not for must not abort the run: %v", err)
	}
	if len(ran) != 3 {
		t.Fatalf("ran %v, want every entry", ran)
	}
	for _, o := range res.Outcomes {
		want := "ok"
		if o.Name == "0-other" {
			want = "failed"
		}
		if o.Status != want {
			t.Errorf("%s: status %q, want %q", o.Name, o.Status, want)
		}
	}
}

// Missing extra tools fail every entry of the kind the same way, so the
// first failure stops the whole kind (Host "") and the source entries
// still run.
func TestUpdateAll_OtherKindToolsMissingStopsEveryEntryOfThatKind(t *testing.T) {
	ran, res, err := otherKindRun(t, fmt.Errorf("check tools: %w", pdfpages.ErrToolsMissing), "1-other")
	if err != nil {
		t.Fatalf("missing poppler must not stop the source entries: %v", err)
	}
	if fmt.Sprint(ran) != "[0-other A B]" {
		t.Fatalf("ran %v, want 0-other then the source entries", ran)
	}
	for _, o := range res.Outcomes {
		if o.Name == "0-other" && (o.Status != "failed" || !errors.Is(o.Err, pdfpages.ErrToolsMissing)) {
			t.Fatalf("other-kind outcome = %+v, want failed with ErrToolsMissing", o)
		}
	}
	if got := outcomeStatus(res); got["1-other"] != "stopped" {
		t.Fatalf("1-other = %q, want stopped", got["1-other"])
	}
	if len(res.Stopped) != 1 || res.Stopped[0].Kind != otherKind || res.Stopped[0].Host != "" || !errors.Is(res.Stopped[0].Cause, pdfpages.ErrToolsMissing) {
		t.Fatalf("stopped %+v, want the whole other kind (Host \"\") on missing tools", res.Stopped)
	}
}

func TestUpdateAll_Source403StopsTheSourceGroup(t *testing.T) {
	reg := mixedReg(t)
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Fetcher: nopFetcher{},
		Resolve: byKind(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}, func(e registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: siteresolve.Kind(e.Kind)}, nil
		}),
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			if o.Name == "A" {
				return Result{}, fetcher.ErrCloudflareExpired
			}
			return Result{}, nil
		},
	})
	if err != nil || len(res.Stopped) != 1 || res.Stopped[0].Kind != siteresolve.KindSource || !errors.Is(res.Stopped[0].Cause, fetcher.ErrCloudflareExpired) {
		t.Fatalf("stopped %+v err %v, want the source group stopped on Cloudflare expiry", res.Stopped, err)
	}
	if len(ran) != 2 || ran[1] != "A" {
		t.Fatalf("ran %v, want 0-other then A, then stop", ran)
	}
	if got := outcomeStatus(res); got["B"] != "stopped" {
		t.Fatalf("B = %q, want stopped", got["B"])
	}
}
