package pipeline

import (
	"bytes"
	"context"
	"log"
	"net"
	"testing"

	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/site/madara"
	sourcesite "github.com/anhpham/downloader/internal/site/source"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// sourceOnly resolves every entry to s as the original source site.
func sourceOnly(s site.Site) func(registry.Entry) (siteresolve.Adapter, error) {
	return byKind(s, nil)
}

// byKind resolves source entries to source and every other entry
// through other; a nil other fails those entries.
func byKind(source site.Site, other func(registry.Entry) (siteresolve.Adapter, error)) func(registry.Entry) (siteresolve.Adapter, error) {
	return func(e registry.Entry) (siteresolve.Adapter, error) {
		if siteresolve.IsSource(siteresolve.Kind(e.Kind)) {
			return siteresolve.Adapter{Site: source, Kind: siteresolve.KindSource}, nil
		}
		if other == nil {
			return siteresolve.For(siteresolve.Kind(e.Kind), nil, nil)
		}
		return other(e)
	}
}

// With no Resolve, every entry gets siteresolve's adapter for its kind,
// built on the run's fetcher and logger.
func TestUpdateAll_DefaultResolveUsesSiteresolve(t *testing.T) {
	reg := newReg(t, map[string]string{
		"S": "https://old.example/s",
		"M": "https://other.example/manga/m/",
		"X": "https://other.example/manga/x/",
	})
	reg.SetKind("M", string(siteresolve.KindMadara))
	reg.SetKind("X", "no-such-kind")
	logger := log.New(&bytes.Buffer{}, "", 0)
	got := map[string]Opts{}
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{}, Logger: logger,
		Runner: func(_ context.Context, o Opts) (Result, error) {
			got[o.Name] = o
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := got["S"].Site.(*sourcesite.Site); !ok || s.Fetcher == nil || got["S"].NoComments {
		t.Fatalf("source entry ran with %+v, want the source adapter", got["S"])
	}
	m, ok := got["M"].Site.(*madara.Site)
	if !ok || m.Fetcher == nil || m.Logger != logger || !got["M"].NoComments || got["M"].Preflight == nil {
		t.Fatalf("madara entry ran with %+v, want the madara adapter with the run's logger", got["M"])
	}
	for _, o := range res.Outcomes {
		if o.Name == "X" && o.Status != "failed" {
			t.Fatalf("unknown kind outcome = %+v, want failed", o)
		}
	}
}

// A domain move rewrites the source entries on the unreachable host
// only, and leaves other hosts and other kinds alone.
func TestUpdateAll_DomainMoveRewritesOnlyTheOldHost(t *testing.T) {
	reg := mixedReg(t)
	reg.Upsert("C", "https://stale.example/c?x=1")
	s := &scriptedSite{
		errByHost: map[string]error{"old.example": &net.DNSError{Err: "no such host", Name: "old.example"}},
		chapters:  []site.Chapter{{Number: "1", URL: "x"}},
	}
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		AskDomain: func(siteresolve.Kind, string, error) string { return "new.example" },
		Resolve: byKind(s, func(registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: otherKind}, nil
		}),
		Runner: func(context.Context, Opts) (Result, error) { return Result{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := registry.Load(reg.Root())
	want := map[string]string{
		"A":       "https://new.example/a",
		"B":       "https://new.example/b",
		"C":       "https://stale.example/c?x=1",
		"0-other": "https://other.example/manga/m/",
	}
	for name, u := range want {
		if e, _ := r2.Get(name); e.URL != u {
			t.Errorf("%s = %s, want %s", name, e.URL, u)
		}
	}
}
