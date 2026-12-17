package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// scriptedSite returns a per-host error or chapter list for ListChapters.
type scriptedSite struct {
	errByHost map[string]error
	chapters  []site.Chapter
	calls     []string
}

func (s *scriptedSite) ListChapters(_ context.Context, mangaURL string) ([]site.Chapter, error) {
	s.calls = append(s.calls, mangaURL)
	u, _ := url.Parse(mangaURL)
	if err, ok := s.errByHost[u.Host]; ok && err != nil {
		return nil, err
	}
	return s.chapters, nil
}
func (s *scriptedSite) ChapterImages(_ context.Context, _ site.Chapter) ([]site.ImageRef, error) {
	return nil, nil
}
func (s *scriptedSite) Search(_ context.Context, _, _ string) ([]site.SearchHit, error) {
	return nil, nil
}

type nopFetcher struct{}

func (nopFetcher) Get(_ context.Context, _ fetcher.Request) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}
func (nopFetcher) Post(_ context.Context, _ fetcher.Request, _ url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}

func newReg(t *testing.T, urls map[string]string) *registry.Registry {
	r, err := registry.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for n, u := range urls {
		r.Upsert(n, u)
	}
	return r
}

func TestUpdateAll_HappyPath(t *testing.T) {
	reg := newReg(t, map[string]string{
		"A": "https://old.example/truyen-tranh/a-1",
		"B": "https://old.example/truyen-tranh/b-2",
	})
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root:     reg.Root(),
		Registry: reg,
		Resolve:  sourceOnly(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}),
		Fetcher:  nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			if o.Mode != Resume {
				t.Fatalf("mode must be Resume, got %v", o.Mode)
			}
			return Result{NewChapters: 3}, nil
		},
		Now: func() time.Time { return time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 2 || ran[0] != "A" || ran[1] != "B" {
		t.Fatalf("ran %v", ran)
	}
	if res.Outcomes[0].NewChapters != 3 || res.Outcomes[0].Status != "ok" {
		t.Fatalf("outcome %+v", res.Outcomes[0])
	}
	e, _ := reg.Get("A")
	if e.LastSynced.IsZero() {
		t.Fatal("LastSynced not touched")
	}
	if len(res.Moved) != 0 {
		t.Fatal("no domain move expected")
	}
}

func TestUpdateAll_CloudflareStopsImmediately(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://old.example/a", "B": "https://old.example/b"})
	asked := false
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root:      reg.Root(),
		Registry:  reg,
		Resolve:   sourceOnly(&scriptedSite{errByHost: map[string]error{"old.example": fetcher.ErrCloudflareExpired}}),
		Fetcher:   nopFetcher{},
		AskDomain: func(siteresolve.Kind, string, error) string { asked = true; return "new.example" },
		Runner:    func(context.Context, Opts) (Result, error) { t.Fatal("runner must not run"); return Result{}, nil },
	})
	if err != nil || len(res.Stopped) != 1 || !errors.Is(res.Stopped[0].Cause, fetcher.ErrCloudflareExpired) {
		t.Fatalf("want the group stopped on ErrCloudflareExpired, got %+v %v", res.Stopped, err)
	}
	if asked {
		t.Fatal("must never ask for a domain on a Cloudflare error")
	}
}

func TestUpdateAll_DomainMovedRewritesAndContinues(t *testing.T) {
	reg := newReg(t, map[string]string{
		"A": "https://old.example/truyen-tranh/a-1",
		"B": "https://old.example/truyen-tranh/b-2",
	})
	s := &scriptedSite{
		errByHost: map[string]error{"old.example": &net.DNSError{Err: "no such host", Name: "old.example"}},
		chapters:  []site.Chapter{{Number: "1", URL: "x"}},
	}
	var gotOld string
	var ranURLs []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root:      reg.Root(),
		Registry:  reg,
		Resolve:   sourceOnly(s),
		Fetcher:   nopFetcher{},
		AskDomain: func(_ siteresolve.Kind, oldHost string, _ error) string { gotOld = oldHost; return "new.example" },
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ranURLs = append(ranURLs, o.MangaURL)
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotOld != "old.example" {
		t.Fatalf("AskDomain got %q", gotOld)
	}
	if len(res.Moved) != 1 || res.Moved[0].To != "new.example" {
		t.Fatalf("result %+v", res)
	}
	for _, u := range ranURLs {
		pu, _ := url.Parse(u)
		if pu.Host != "new.example" {
			t.Fatalf("runner got un-rewritten url %s", u)
		}
	}
	e, _ := reg.Get("B")
	if e.URL != "https://new.example/truyen-tranh/b-2" {
		t.Fatalf("registry not rewritten: %s", e.URL)
	}
	// registry must be persisted
	r2, _ := registry.Load(reg.Root())
	e2, _ := r2.Get("A")
	if e2.URL != "https://new.example/truyen-tranh/a-1" {
		t.Fatalf("rewrite not saved: %s", e2.URL)
	}
	// Preflight must probe only the first registered manga (twice: once
	// against the old host, once to verify the candidate) before the
	// main loop runs anything.
	wantCalls := []string{
		"https://old.example/truyen-tranh/a-1",
		"https://new.example/truyen-tranh/a-1",
	}
	if len(s.calls) != len(wantCalls) {
		t.Fatalf("ListChapters calls = %v, want %v", s.calls, wantCalls)
	}
	for i, want := range wantCalls {
		if s.calls[i] != want {
			t.Fatalf("call %d = %q, want %q", i, s.calls[i], want)
		}
	}
}

func TestUpdateAll_DomainMovedAbortWhenNoAnswer(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://old.example/a"})
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root:      reg.Root(),
		Registry:  reg,
		Resolve:   sourceOnly(&scriptedSite{errByHost: map[string]error{"old.example": &net.DNSError{Err: "no such host"}}}),
		Fetcher:   nopFetcher{},
		AskDomain: func(siteresolve.Kind, string, error) string { return "" },
	})
	if err != nil || len(res.Stopped) != 1 || !errors.Is(res.Stopped[0].Cause, ErrDomainMoved) {
		t.Fatalf("want the group stopped on ErrDomainMoved, got %+v %v", res.Stopped, err)
	}
}

func TestUpdateAll_NewHostAlsoFailsIsError(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://old.example/a"})
	s := &scriptedSite{errByHost: map[string]error{
		"old.example": &net.DNSError{Err: "no such host"},
		"new.example": &net.DNSError{Err: "no such host"},
	}}
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Resolve: sourceOnly(s), Fetcher: nopFetcher{},
		AskDomain: func(siteresolve.Kind, string, error) string { return "new.example" },
	})
	if err != nil || len(res.Stopped) != 1 || !errors.Is(res.Stopped[0].Cause, ErrDomainMoved) {
		t.Fatalf("want the group stopped on ErrDomainMoved, got %+v %v", res.Stopped, err)
	}
	e, _ := reg.Get("A")
	if e.URL != "https://old.example/a" {
		t.Fatal("registry must not be rewritten when the new host also fails")
	}
}

func TestUpdateAll_PerMangaFailuresContinue(t *testing.T) {
	reg := newReg(t, map[string]string{
		"A": "https://h.example/a", "B": "https://h.example/b", "C": "https://h.example/c",
	})
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Resolve: sourceOnly(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}),
		Fetcher: nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			switch o.Name {
			case "A":
				return Result{}, ErrNoArchive
			case "B":
				return Result{}, ErrAnotherInstance
			}
			return Result{NewChapters: 1}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "no-archive", "B": "busy", "C": "ok"}
	for _, o := range res.Outcomes {
		if o.Status != want[o.Name] {
			t.Fatalf("%s status %q want %q", o.Name, o.Status, want[o.Name])
		}
	}
}

func TestUpdateAll_CloudflareMidLoopStops(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://h.example/a", "B": "https://h.example/b"})
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Resolve: sourceOnly(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}),
		Fetcher: nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			return Result{}, fetcher.ErrCloudflareExpired
		},
	})
	if err != nil || len(res.Stopped) != 1 || !errors.Is(res.Stopped[0].Cause, fetcher.ErrCloudflareExpired) {
		t.Fatalf("want the group stopped on a cloudflare error, got %+v %v", res.Stopped, err)
	}
	if len(ran) != 1 {
		t.Fatalf("must stop after first cloudflare failure, ran %v", ran)
	}
	if len(res.Outcomes) != 2 || res.Outcomes[0].Status != "failed" || res.Outcomes[1].Status != "stopped" {
		t.Fatalf("outcomes %+v", res.Outcomes)
	}
}

func TestUpdateAll_MissingEncoderStops(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://h.example/a", "B": "https://h.example/b"})
	var ran []string
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg,
		Resolve: sourceOnly(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}),
		Fetcher: nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			return Result{}, fmt.Errorf("check encoder: %w", pageformat.ErrEncoderMissing)
		},
	})
	if !errors.Is(err, pageformat.ErrEncoderMissing) {
		t.Fatalf("want ErrEncoderMissing, got %v", err)
	}
	if len(ran) != 1 {
		t.Fatalf("must stop after the first missing-encoder failure, ran %v", ran)
	}
}

func TestUpdateAll_EmptyRegistry(t *testing.T) {
	reg := newReg(t, nil)
	res, err := UpdateAll(context.Background(), UpdateAllOpts{Root: reg.Root(), Registry: reg, Resolve: sourceOnly(&scriptedSite{}), Fetcher: nopFetcher{}})
	if err != nil || len(res.Outcomes) != 0 {
		t.Fatalf("empty registry should be a no-op, got %+v %v", res, err)
	}
}

func TestUpdateAll_SkipsFinished(t *testing.T) {
	reg := newReg(t, map[string]string{
		"A": "https://h.example/a", "B": "https://h.example/b", "C": "https://h.example/c",
	})
	reg.SetFinished("A", true) // A is first alphabetically: preflight must not probe it
	reg.SetFinished("C", true)
	s := &scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Resolve: sourceOnly(s), Fetcher: nopFetcher{},
		Runner: func(_ context.Context, o Opts) (Result, error) {
			ran = append(ran, o.Name)
			return Result{NewChapters: 1}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ran) != 1 || ran[0] != "B" {
		t.Fatalf("only B should run, ran %v", ran)
	}
	for _, u := range s.calls {
		if strings.Contains(u, "/a") || strings.Contains(u, "/c") {
			t.Fatalf("finished manga must not be probed: %v", s.calls)
		}
	}
	if len(res.Outcomes) != 3 {
		t.Fatalf("all entries should appear in outcomes, got %d", len(res.Outcomes))
	}
	want := map[string]string{"A": "finished", "B": "ok", "C": "finished"}
	for _, o := range res.Outcomes {
		if o.Status != want[o.Name] {
			t.Fatalf("%s status %q want %q", o.Name, o.Status, want[o.Name])
		}
	}
	if a, _ := reg.Get("A"); !a.LastSynced.IsZero() {
		t.Fatal("finished entries must not be touched")
	}
}

func TestUpdateAll_AllFinishedIsNoop(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://h.example/a"})
	reg.SetFinished("A", true)
	s := &scriptedSite{}
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Resolve: sourceOnly(s), Fetcher: nopFetcher{},
		Runner: func(context.Context, Opts) (Result, error) { t.Fatal("runner must not run"); return Result{}, nil },
	})
	if err != nil || len(s.calls) != 0 || len(res.Outcomes) != 1 || res.Outcomes[0].Status != "finished" {
		t.Fatalf("res=%+v err=%v calls=%v", res, err, s.calls)
	}
}

// A run whose only problem is empty chapters is ok, and its empty
// count reaches the outcome.
func TestUpdateAll_EmptyChaptersAreOk(t *testing.T) {
	reg := newReg(t, map[string]string{"A": "https://old.example/truyen-tranh/a-1"})
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root:     reg.Root(),
		Registry: reg,
		Resolve:  sourceOnly(&scriptedSite{chapters: []site.Chapter{{Number: "1", URL: "x"}}}),
		Fetcher:  nopFetcher{},
		Runner: func(context.Context, Opts) (Result, error) {
			return Result{NewChapters: 1, Empty: 2}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if o := res.Outcomes[0]; o.Status != "ok" || o.Empty != 2 || o.NewChapters != 1 {
		t.Fatalf("outcome %+v, want ok with Empty 2", o)
	}
}
