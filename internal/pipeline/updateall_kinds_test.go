package pipeline

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

const otherKind = "other"

// mixedReg holds two source entries on old.example and one entry of
// another kind on other.example. "0-other" sorts first, so it is the
// first active entry.
func mixedReg(t *testing.T) *registry.Registry {
	reg := newReg(t, map[string]string{
		"A":       "https://old.example/a",
		"B":       "https://old.example/b",
		"0-other": "https://other.example/manga/m/",
	})
	reg.SetKind("0-other", otherKind)
	return reg
}

func TestUpdateAll_PerEntryAdapter(t *testing.T) {
	reg := mixedReg(t)
	source := &scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}
	other := &scriptedSite{}
	preflight := func() error { return nil }
	var resolved []string
	got := map[string]Opts{}
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve: byKind(source, func(e registry.Entry) (siteresolve.Adapter, error) {
			resolved = append(resolved, e.URL)
			return siteresolve.Adapter{Site: other, Kind: siteresolve.Kind(e.Kind), NoComments: true, Preflight: preflight, Forbidden: siteresolve.ForbiddenRefusal}, nil
		}),
		Runner: func(_ context.Context, o Opts) (Result, error) {
			got[o.Name] = o
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != 1 || resolved[0] != "https://other.example/manga/m/" {
		t.Fatalf("Resolve called for %v, want only the other-kind entry", resolved)
	}
	if o := got["0-other"]; o.Site != other || !o.NoComments || o.Preflight == nil {
		t.Fatalf("other-kind entry ran with %+v", o)
	}
	for _, name := range []string{"A", "B"} {
		if o := got[name]; o.Site != source || o.NoComments || o.Preflight != nil {
			t.Fatalf("%s ran with %+v, want the source adapter", name, o)
		}
	}
	// Preflight probes the first source entry, never a kind that uses
	// no cookie.
	if len(source.calls) != 1 || source.calls[0] != "https://old.example/a" {
		t.Fatalf("source probes = %v", source.calls)
	}
	if len(other.calls) != 0 {
		t.Fatalf("other-kind site was probed: %v", other.calls)
	}
}

func TestUpdateAll_DomainMoveKeepsOtherKindURL(t *testing.T) {
	reg := mixedReg(t)
	s := &scriptedSite{
		errByHost: map[string]error{"old.example": &net.DNSError{Err: "no such host", Name: "old.example"}},
		chapters:  []site.Chapter{{Number: "1", URL: "x"}},
	}
	asked := ""
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		AskDomain: func(_ siteresolve.Kind, old string, _ error) string { asked = old; return "new.example" },
		Resolve: byKind(s, func(registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: otherKind}, nil
		}),
		Runner: func(context.Context, Opts) (Result, error) { return Result{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked != "old.example" {
		t.Fatalf("AskDomain got %q, want old.example", asked)
	}
	r2, _ := registry.Load(reg.Root())
	if e, _ := r2.Get("0-other"); e.URL != "https://other.example/manga/m/" {
		t.Fatalf("other-kind URL rewritten: %s", e.URL)
	}
	if e, _ := r2.Get("A"); e.URL != "https://new.example/a" {
		t.Fatalf("source URL not rewritten: %s", e.URL)
	}
}

func TestUpdateAll_NoSourceEntrySkipsPreflight(t *testing.T) {
	reg := newReg(t, map[string]string{"M": "https://other.example/manga/m/"})
	reg.SetKind("M", otherKind)
	source := &scriptedSite{}
	ran := 0
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		AskDomain: func(siteresolve.Kind, string, error) string { t.Fatal("must not ask for a domain"); return "" },
		Resolve: byKind(source, func(registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{Site: &scriptedSite{}, Kind: otherKind}, nil
		}),
		Runner: func(context.Context, Opts) (Result, error) { ran++; return Result{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(source.calls) != 0 {
		t.Fatalf("source site probed with no source entries: %v", source.calls)
	}
	if ran != 1 {
		t.Fatalf("runner ran %d times, want 1", ran)
	}
}

func TestUpdateAll_UnresolvableKindFailsThatEntryOnly(t *testing.T) {
	reg := mixedReg(t)
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Resolve: byKind(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}, nil),
		Fetcher: nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 2 {
		t.Fatalf("ran %v, want A and B", ran)
	}
	for _, o := range res.Outcomes {
		if o.Name == "0-other" && (o.Status != "failed" || o.Err == nil) {
			t.Fatalf("other-kind outcome = %+v, want failed", o)
		}
	}
}

func TestUpdateAll_ResolveErrorFailsThatEntryOnly(t *testing.T) {
	reg := mixedReg(t)
	boom := errors.New("unknown kind")
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Fetcher: nopFetcher{},
		Resolve: byKind(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}, func(registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.Adapter{}, boom
		}),
		Runner: func(context.Context, Opts) (Result, error) { return Result{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range res.Outcomes {
		if o.Name == "0-other" && !errors.Is(o.Err, boom) {
			t.Fatalf("other-kind outcome = %+v, want the resolve error", o)
		}
	}
}

func TestFirstEntryOfGroup(t *testing.T) {
	reg := mixedReg(t)
	name, ok := FirstEntryOfGroup(reg, siteresolve.KindSource, "old.example")
	if !ok || name != "A" {
		t.Fatalf("FirstEntryOfGroup = %q %v, want A", name, ok)
	}
	if name, _ := FirstEntryOfGroup(reg, "", "old.example"); name != "A" {
		t.Fatalf("the empty kind must mean the source, got %q", name)
	}
	reg.SetFinished("A", true)
	if name, _ := FirstEntryOfGroup(reg, siteresolve.KindSource, "old.example"); name != "B" {
		t.Fatalf("finished entries must be skipped, got %q", name)
	}
	if name, _ := FirstEntryOfGroup(reg, otherKind, "other.example"); name != "0-other" {
		t.Fatalf("other kind = %q, want 0-other", name)
	}
	if _, ok := FirstEntryOfGroup(reg, siteresolve.KindSource, "other.example"); ok {
		t.Fatal("no source entry on other.example should report false")
	}
}
