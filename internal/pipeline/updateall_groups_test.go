package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// realKinds resolves each entry to siteresolve's adapter for its kind
// (so its Kind and Forbidden policy are the real ones) reading through
// the scripted site for that kind.
func realKinds(sites map[siteresolve.Kind]site.Site) func(registry.Entry) (siteresolve.Adapter, error) {
	return func(e registry.Entry) (siteresolve.Adapter, error) {
		a, err := siteresolve.For(siteresolve.Kind(e.Kind), nil, nil)
		if err != nil {
			return a, err
		}
		a.Site = sites[a.Kind]
		a.Preflight = nil
		return a, nil
	}
}

// fakeHealer stands in for the fetcher's User-Agent repair. byHost maps
// a host to the User-Agent its token is bound to; a host it does not
// list accepts the current one. errByHost makes the probe fail.
type fakeHealer struct {
	ua        string
	byHost    map[string]string
	errByHost map[string]error
	probed    []string
}

func (h *fakeHealer) HealUserAgent(_ context.Context, probeURL string) (string, bool, error) {
	host := hostOf(probeURL)
	h.probed = append(h.probed, host)
	if err := h.errByHost[host]; err != nil {
		return "", false, err
	}
	want, ok := h.byHost[host]
	if !ok {
		return h.ua, false, nil
	}
	changed := want != h.ua
	h.ua = want
	return want, changed, nil
}
func (h *fakeHealer) UserAgent() string      { return h.ua }
func (h *fakeHealer) SetUserAgent(ua string) { h.ua = ua }

func outcomeStatus(res UpdateAllResult) map[string]string {
	out := map[string]string{}
	for _, o := range res.Outcomes {
		out[o.Name] = o.Status
	}
	return out
}

func recordRunner(ran *[]string, fail map[string]error) func(context.Context, Opts) (Result, error) {
	var mu sync.Mutex
	return func(_ context.Context, o Opts) (Result, error) {
		mu.Lock()
		*ran = append(*ran, o.Name)
		mu.Unlock()
		return Result{}, fail[o.Name]
	}
}

func TestUpdateAll_KindFilter(t *testing.T) {
	newMixed := func(t *testing.T) *registry.Registry {
		reg := newReg(t, map[string]string{
			"s1": "https://src.example/a",
			"s2": "https://src.example/b",
			"c1": "https://cs.example/truyen-tranh/c",
			"m1": "https://wp.example/manga/m/",
		})
		reg.SetKind("s2", string(siteresolve.KindSource)) // a stored "source" is the source too
		reg.SetKind("c1", string(siteresolve.KindComicService))
		reg.SetKind("m1", string(siteresolve.KindMadara))
		return reg
	}
	sites := map[siteresolve.Kind]site.Site{
		siteresolve.KindSource:       &scriptedSite{},
		siteresolve.KindComicService: &scriptedSite{},
		siteresolve.KindMadara:       &scriptedSite{},
	}
	cases := []struct {
		name  string
		kinds []siteresolve.Kind
		want  []string
	}{
		{"all kinds", nil, []string{"c1", "m1", "s1", "s2"}},
		{"empty kind is source", []siteresolve.Kind{""}, []string{"s1", "s2"}},
		{"source", []siteresolve.Kind{siteresolve.KindSource}, []string{"s1", "s2"}},
		{"two kinds", []siteresolve.Kind{siteresolve.KindComicService, siteresolve.KindMadara}, []string{"c1", "m1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := newMixed(t)
			var ran []string
			res, err := UpdateAll(context.Background(), UpdateAllOpts{
				Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
				Kinds:   tc.kinds,
				Resolve: realKinds(sites),
				Runner:  recordRunner(&ran, nil),
			})
			if err != nil {
				t.Fatal(err)
			}
			sort.Strings(ran)
			if fmt.Sprint(ran) != fmt.Sprint(tc.want) {
				t.Fatalf("ran %v, want %v", ran, tc.want)
			}
			var names []string
			for _, o := range res.Outcomes {
				names = append(names, o.Name)
			}
			sort.Strings(names)
			if fmt.Sprint(names) != fmt.Sprint(tc.want) {
				t.Fatalf("outcomes for %v, want only %v", names, tc.want)
			}
		})
	}

	t.Run("finished-only early return respects the filter", func(t *testing.T) {
		reg := newMixed(t)
		reg.SetFinished("s1", true)
		reg.SetFinished("s2", true)
		src := &scriptedSite{}
		res, err := UpdateAll(context.Background(), UpdateAllOpts{
			Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
			Kinds:   []siteresolve.Kind{siteresolve.KindSource},
			Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindSource: src}),
			Runner: func(context.Context, Opts) (Result, error) {
				t.Fatal("runner must not run when every filtered entry is finished")
				return Result{}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := outcomeStatus(res); len(got) != 2 || got["s1"] != "finished" || got["s2"] != "finished" {
			t.Fatalf("outcomes %v, want s1 and s2 finished only", got)
		}
		if len(src.calls) != 0 {
			t.Fatalf("probed %v with nothing active", src.calls)
		}
	})
}

func TestUpdateAll_KindRunIgnoresOtherKinds(t *testing.T) {
	for name, srcErr := range map[string]error{
		"unreachable": &net.DNSError{Err: "no such host", Name: "src.example"},
		"403":         fmt.Errorf("list: %w", fetcher.ErrCloudflareExpired),
	} {
		t.Run(name, func(t *testing.T) {
			reg := newReg(t, map[string]string{
				"a-src": "https://src.example/a",
				"b-cs":  "https://cs.example/truyen-tranh/b",
			})
			reg.SetKind("b-cs", string(siteresolve.KindComicService))
			src := &scriptedSite{errByHost: map[string]error{"src.example": srcErr}}
			cs := &scriptedSite{}
			healer := &fakeHealer{ua: "UA", errByHost: map[string]error{"src.example": srcErr}}
			var ran []string
			res, err := UpdateAll(context.Background(), UpdateAllOpts{
				Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
				Kinds:  []siteresolve.Kind{siteresolve.KindComicService},
				Healer: healer,
				Resolve: realKinds(map[siteresolve.Kind]site.Site{
					siteresolve.KindSource: src, siteresolve.KindComicService: cs,
				}),
				AskDomain: func(siteresolve.Kind, string, error) string {
					t.Fatal("must not ask for a domain in a comicservice-only run")
					return ""
				},
				Runner: recordRunner(&ran, nil),
			})
			if err != nil || len(res.Stopped) != 0 {
				t.Fatalf("err=%v stopped=%+v, want a clean run", err, res.Stopped)
			}
			if fmt.Sprint(ran) != "[b-cs]" {
				t.Fatalf("ran %v, want only b-cs", ran)
			}
			if len(src.calls) != 0 || fmt.Sprint(healer.probed) != "[cs.example]" {
				t.Fatalf("source probed: site %v, heal %v", src.calls, healer.probed)
			}
		})
	}
}

// twoHostReg holds comicservice entries on two hosts, interleaved in
// name order: a-y, b-x, c-y, d-x.
func twoHostReg(t *testing.T) *registry.Registry {
	reg := newReg(t, map[string]string{
		"a-y": "https://y.example/truyen-tranh/a",
		"b-x": "https://x.example/truyen-tranh/b",
		"c-y": "https://y.example/truyen-tranh/c",
		"d-x": "https://x.example/truyen-tranh/d",
	})
	for _, n := range []string{"a-y", "b-x", "c-y", "d-x"} {
		reg.SetKind(n, string(siteresolve.KindComicService))
	}
	return reg
}

func TestUpdateAll_ForbiddenStopsOnlyThatGroup(t *testing.T) {
	forbidden := fmt.Errorf("list: %w", fetcher.ErrCloudflareExpired)
	check := func(t *testing.T, res UpdateAllResult, err error, ran []string, wantRan string, want map[string]string) {
		t.Helper()
		if err != nil {
			t.Fatalf("a 403 on one host must not fail the run: %v", err)
		}
		if fmt.Sprint(ran) != wantRan {
			t.Fatalf("ran %v, want %s", ran, wantRan)
		}
		if len(res.Stopped) != 1 || res.Stopped[0].Kind != siteresolve.KindComicService ||
			res.Stopped[0].Host != "y.example" || !errors.Is(res.Stopped[0].Cause, fetcher.ErrCloudflareExpired) {
			t.Fatalf("stopped %+v, want comicservice y.example on a 403", res.Stopped)
		}
		if got := outcomeStatus(res); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("outcomes %v, want %v", got, want)
		}
	}

	t.Run("preflight", func(t *testing.T) {
		reg := twoHostReg(t)
		cs := &scriptedSite{errByHost: map[string]error{"y.example": forbidden}}
		var ran []string
		res, err := UpdateAll(context.Background(), UpdateAllOpts{
			Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
			Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: cs}),
			Runner:  recordRunner(&ran, nil),
		})
		check(t, res, err, ran, "[b-x d-x]", map[string]string{"a-y": "stopped", "b-x": "ok", "c-y": "stopped", "d-x": "ok"})
	})

	t.Run("mid-run", func(t *testing.T) {
		reg := twoHostReg(t)
		cs := &scriptedSite{}
		var ran []string
		res, err := UpdateAll(context.Background(), UpdateAllOpts{
			Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
			Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: cs}),
			Runner:  recordRunner(&ran, map[string]error{"a-y": forbidden}),
		})
		check(t, res, err, ran, "[a-y b-x d-x]", map[string]string{"a-y": "failed", "b-x": "ok", "c-y": "stopped", "d-x": "ok"})
	})
}

func TestUpdateAll_HealOtherErrorStopsGroupOnly(t *testing.T) {
	reg := twoHostReg(t)
	boom := errors.New("probe https://y.example/truyen-tranh/a: unexpected status 404")
	healer := &fakeHealer{ua: "UA", errByHost: map[string]error{"y.example": boom}}
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Healer:  healer,
		Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: &scriptedSite{}}),
		Runner:  recordRunner(&ran, nil),
	})
	if err != nil {
		t.Fatalf("a heal error must not fail the run: %v", err)
	}
	if fmt.Sprint(ran) != "[b-x d-x]" {
		t.Fatalf("ran %v, want only x.example's entries", ran)
	}
	if len(res.Stopped) != 1 || res.Stopped[0].Host != "y.example" || !errors.Is(res.Stopped[0].Cause, boom) {
		t.Fatalf("stopped %+v, want y.example with the heal error", res.Stopped)
	}
}

func TestUpdateAll_ConflictingUserAgentStopsSecondGroup(t *testing.T) {
	cases := []struct {
		name  string
		bound map[string]string // host → User-Agent its token is bound to
		saved string            // User-Agent persisted, "" for none
	}{
		// y.example (first) heals to 151; x.example's token needs 150.
		{"first group healed", map[string]string{"y.example": "UA-151", "x.example": "UA-150"}, "UA-151"},
		// y.example accepts 150 as stored; x.example would move it to 151.
		{"first group kept the stored one", map[string]string{"y.example": "UA-150", "x.example": "UA-151"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := twoHostReg(t)
			healer := &fakeHealer{ua: "UA-150", byHost: tc.bound}
			var saved []string
			var ran []string
			res, err := UpdateAll(context.Background(), UpdateAllOpts{
				Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
				Healer:            healer,
				OnUserAgentHealed: func(ua string) { saved = append(saved, ua) },
				Resolve:           realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: &scriptedSite{}}),
				Runner:            recordRunner(&ran, nil),
			})
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(ran) != "[a-y c-y]" {
				t.Fatalf("ran %v, want only y.example's entries", ran)
			}
			if len(res.Stopped) != 1 || res.Stopped[0].Host != "x.example" || !errors.Is(res.Stopped[0].Cause, ErrUserAgentConflict) {
				t.Fatalf("stopped %+v, want x.example on a User-Agent conflict", res.Stopped)
			}
			if healer.ua != tc.bound["y.example"] {
				t.Fatalf("User-Agent left at %q, want y.example's %q", healer.ua, tc.bound["y.example"])
			}
			if want := tc.saved; fmt.Sprint(saved) != fmt.Sprint(nonEmpty(want)) {
				t.Fatalf("saved %v, want %v", saved, nonEmpty(want))
			}
		})
	}
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func TestUpdateAll_EncoderMissingAbortsAll(t *testing.T) {
	reg := newReg(t, map[string]string{
		"a-src": "https://src.example/a",
		"b-cs":  "https://cs.example/truyen-tranh/b",
		"c-src": "https://src.example/c",
	})
	reg.SetKind("b-cs", string(siteresolve.KindComicService))
	var ran []string
	_, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve: realKinds(map[siteresolve.Kind]site.Site{
			siteresolve.KindSource: &scriptedSite{}, siteresolve.KindComicService: &scriptedSite{},
		}),
		Runner: recordRunner(&ran, map[string]error{"a-src": fmt.Errorf("check encoder: %w", pageformat.ErrEncoderMissing)}),
	})
	if !errors.Is(err, pageformat.ErrEncoderMissing) {
		t.Fatalf("err = %v, want ErrEncoderMissing", err)
	}
	if fmt.Sprint(ran) != "[a-src]" {
		t.Fatalf("ran %v: a missing encoder must stop every kind", ran)
	}
}

func TestUpdateAll_DomainMoveOnlyOldHost(t *testing.T) {
	reg := newReg(t, map[string]string{
		"a-x":   "https://x.example/truyen-tranh/a",
		"b-y":   "https://y.example/truyen-tranh/b",
		"c-x":   "https://x.example/truyen-tranh/c",
		"d-src": "https://x.example/d", // the source kind on the same host
	})
	for _, n := range []string{"a-x", "b-y", "c-x"} {
		reg.SetKind(n, string(siteresolve.KindComicService))
	}
	dns := &net.DNSError{Err: "no such host", Name: "x.example"}
	cs := &scriptedSite{errByHost: map[string]error{"x.example": dns}}
	src := &scriptedSite{errByHost: map[string]error{"x.example": dns}}
	var asked []string
	var ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: cs, siteresolve.KindSource: src}),
		AskDomain: func(kind siteresolve.Kind, oldHost string, _ error) string {
			asked = append(asked, string(kind)+" "+oldHost)
			if kind == siteresolve.KindComicService {
				return "new.example"
			}
			return ""
		},
		Runner: recordRunner(&ran, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(asked) != "[comicservice x.example source x.example]" {
		t.Fatalf("asked %v", asked)
	}
	r2, _ := registry.Load(reg.Root())
	want := map[string]string{
		"a-x":   "https://new.example/truyen-tranh/a",
		"b-y":   "https://y.example/truyen-tranh/b",
		"c-x":   "https://new.example/truyen-tranh/c",
		"d-src": "https://x.example/d",
	}
	for name, u := range want {
		if e, _ := r2.Get(name); e.URL != u {
			t.Errorf("%s = %s, want %s", name, e.URL, u)
		}
	}
	if len(res.Moved) != 1 || res.Moved[0] != (MovedHost{Kind: siteresolve.KindComicService, From: "x.example", To: "new.example"}) {
		t.Fatalf("moved %+v", res.Moved)
	}
	if len(res.Stopped) != 1 || res.Stopped[0].Kind != siteresolve.KindSource || !errors.Is(res.Stopped[0].Cause, ErrDomainMoved) {
		t.Fatalf("stopped %+v, want the source group with no new domain", res.Stopped)
	}
	if fmt.Sprint(ran) != "[a-x b-y c-x]" {
		t.Fatalf("ran %v", ran)
	}
}

func TestUpdateAll_DomainMoveNeedsToken(t *testing.T) {
	reg := newReg(t, map[string]string{"a": "https://x.example/truyen-tranh/a"})
	reg.SetKind("a", string(siteresolve.KindComicService))
	cs := &scriptedSite{errByHost: map[string]error{
		"x.example":   &net.DNSError{Err: "no such host", Name: "x.example"},
		"new.example": fmt.Errorf("list: %w", fetcher.ErrCloudflareExpired),
	}}
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve:   realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: cs}),
		AskDomain: func(siteresolve.Kind, string, error) string { return "new.example" },
		Runner: func(context.Context, Opts) (Result, error) {
			t.Fatal("a stopped group must not run")
			return Result{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stopped) != 1 {
		t.Fatalf("stopped %+v", res.Stopped)
	}
	s := res.Stopped[0]
	if s.Kind != siteresolve.KindComicService || s.Host != "x.example" || s.NewHost != "new.example" || !errors.Is(s.Cause, fetcher.ErrCloudflareExpired) {
		t.Fatalf("stopped %+v, want x.example needing new.example's token", s)
	}
	r2, _ := registry.Load(reg.Root())
	if e, _ := r2.Get("a"); e.URL != "https://x.example/truyen-tranh/a" {
		t.Fatalf("registry rewritten to %s before the new host has a token", e.URL)
	}
	if len(res.Moved) != 0 {
		t.Fatalf("moved %+v", res.Moved)
	}
}

// Pin: two update-all runs limited to different kinds, at the same
// time, keep both runs' LastSynced. It holds because Registry.Save
// replays each process's own changes onto the file under its lock.
func TestUpdateAll_ConcurrentKindsKeepBothTouches(t *testing.T) {
	root := t.TempDir()
	seed, _ := registry.Load(root)
	seed.Upsert("a-src", "https://src.example/a")
	seed.Upsert("b-cs", "https://cs.example/truyen-tranh/b")
	seed.SetKind("b-cs", string(siteresolve.KindComicService))
	if err := seed.Save(); err != nil {
		t.Fatal(err)
	}
	sites := map[siteresolve.Kind]site.Site{siteresolve.KindSource: &scriptedSite{}, siteresolve.KindComicService: &scriptedSite{}}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, kind := range []siteresolve.Kind{siteresolve.KindSource, siteresolve.KindComicService} {
		reg, err := registry.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = UpdateAll(context.Background(), UpdateAllOpts{
				Root: root, Registry: reg, Fetcher: nopFetcher{},
				Kinds:   []siteresolve.Kind{kind},
				Resolve: realKinds(sites),
				Runner: func(context.Context, Opts) (Result, error) {
					time.Sleep(20 * time.Millisecond)
					return Result{}, nil
				},
			})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	r2, _ := registry.Load(root)
	for _, n := range []string{"a-src", "b-cs"} {
		if e, _ := r2.Get(n); e.LastSynced.IsZero() {
			t.Errorf("%s lost its LastSynced", n)
		}
	}
}

// A token covers a site with and without "www.", so both spellings of a
// host are one group: one heal, one probe, one domain question, and the
// move rewrites the entries on either spelling.
func TestUpdateAll_WwwAndBareHostAreOneGroup(t *testing.T) {
	reg := newReg(t, map[string]string{
		"a": "https://www.x.example/truyen-tranh/a",
		"b": "https://x.example/truyen-tranh/b",
		"c": "https://y.example/truyen-tranh/c",
	})
	for _, n := range []string{"a", "b", "c"} {
		reg.SetKind(n, string(siteresolve.KindComicService))
	}
	dns := &net.DNSError{Err: "no such host", Name: "x.example"}
	cs := &scriptedSite{errByHost: map[string]error{"www.x.example": dns, "x.example": dns}}
	healer := &fakeHealer{ua: "UA"}
	var asked, ran []string
	res, err := UpdateAll(context.Background(), UpdateAllOpts{
		Root: reg.Root(), Registry: reg, Fetcher: nopFetcher{},
		Resolve: realKinds(map[siteresolve.Kind]site.Site{siteresolve.KindComicService: cs}),
		Healer:  healer,
		AskDomain: func(_ siteresolve.Kind, oldHost string, _ error) string {
			asked = append(asked, oldHost)
			return "new.example"
		},
		Runner: recordRunner(&ran, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(healer.probed) != "[www.x.example y.example]" {
		t.Fatalf("healed against %v, want one heal per site", healer.probed)
	}
	if fmt.Sprint(asked) != "[x.example]" {
		t.Fatalf("asked %v, want one question for both spellings", asked)
	}
	r2, _ := registry.Load(reg.Root())
	want := map[string]string{
		"a": "https://new.example/truyen-tranh/a",
		"b": "https://new.example/truyen-tranh/b",
		"c": "https://y.example/truyen-tranh/c",
	}
	for name, u := range want {
		if e, _ := r2.Get(name); e.URL != u {
			t.Errorf("%s = %s, want %s", name, e.URL, u)
		}
	}
	if len(res.Stopped) != 0 || fmt.Sprint(ran) != "[a b c]" {
		t.Fatalf("stopped %+v ran %v, want every entry run", res.Stopped, ran)
	}
}
