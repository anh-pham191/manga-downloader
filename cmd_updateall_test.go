package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

func TestFormatSummary(t *testing.T) {
	res := pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Gintama", NewChapters: 2, MissingImages: 3, Status: "ok"},
		{Name: "Naruto", Status: "no-archive", Err: pipeline.ErrNoArchive},
		{Name: "One Piece", Status: "failed", Err: errors.New("boom")},
	}}
	s := formatSummary(res)
	for _, want := range []string{"Gintama", "2", "ok", "Naruto", "no-archive", "One Piece", "failed", "boom", "new chapters: 2", "missing images: 3", "failed: 2", "MISSING IMG"} {
		if !strings.Contains(s, want) {
			t.Fatalf("summary missing %q:\n%s", want, s)
		}
	}
}

func TestPromptDomain_ReadsLine(t *testing.T) {
	var out strings.Builder
	ask := promptDomain(strings.NewReader("  new.example.com \n"), &out)
	got := ask(siteresolve.KindComicService, "old.example.com", errors.New("no such host"))
	if got != "new.example.com" {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(out.String(), "old.example.com") || !strings.Contains(out.String(), "no such host") || !strings.Contains(out.String(), "comicservice") {
		t.Fatalf("prompt must show evidence:\n%s", out.String())
	}
}

func TestPromptDomain_EmptyAborts(t *testing.T) {
	ask := promptDomain(strings.NewReader("\n"), &strings.Builder{})
	if got := ask(siteresolve.KindSource, "x", errors.New("e")); got != "" {
		t.Fatalf("expected abort, got %q", got)
	}
}

func TestFormatSummary_EmptyChaptersCountedNotFailed(t *testing.T) {
	s := formatSummary(pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Sample Manga", NewChapters: 1, Empty: 2, Status: "ok"},
	}})
	if !strings.Contains(s, "empty chapters: 2") || !strings.Contains(s, "failed: 0") {
		t.Fatalf("summary:\n%s", s)
	}
}

func TestFormatSummary_FinishedNotCountedAsFailure(t *testing.T) {
	s := formatSummary(pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Slam Dunk", Status: "finished"},
		{Name: "One Piece", NewChapters: 1, Status: "ok"},
	}})
	if !strings.Contains(s, "finished") || !strings.Contains(s, "failed: 0") || !strings.Contains(s, "finished: 1") {
		t.Fatalf("summary:\n%s", s)
	}
}

// hostErrFetcher fails every GET to a host in errByHost and answers the
// rest with body, or a plain source-site page when body is "".
type hostErrFetcher struct {
	errByHost map[string]error
	body      string
}

func (f hostErrFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	u, _ := url.Parse(req.URL)
	if err := f.errByHost[u.Hostname()]; err != nil {
		return nil, err
	}
	if f.body != "" {
		return &fetcher.Response{Body: []byte(f.body)}, nil
	}
	return &fetcher.Response{Body: []byte(plainSourcePage)}, nil
}

func (hostErrFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return nil, errors.New("unexpected POST")
}

// captureOutput runs fn with stdout and stderr both going to one pipe,
// in the order written, as in a log file both are redirected to.
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()
	fn()
	w.Close()
	return <-done
}

func TestUpdateAll_StoppedReportedAndExit1(t *testing.T) {
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	reg.Upsert("Sample Manga", "https://src.example.com/truyen-tranh/sample-manga")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	useFetcher(t, hostErrFetcher{errByHost: map[string]error{
		"src.example.com": fmt.Errorf("fetch: %w", fetcher.ErrCloudflareExpired),
	}})
	var code int
	out := captureOutput(t, func() { code = runUpdateAll([]string{"--out", dir}) })
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	if !strings.Contains(out, `src.example.com: token expired or missing — run "downloader set-token src.example.com <value>"`) {
		t.Fatalf("no set-token hint for the stopped host:\n%s", out)
	}
	if hint, summary := strings.Index(out, "set-token src.example.com"), strings.Index(out, "NAME"); hint > summary {
		t.Fatalf("hints must come before the summary:\n%s", out)
	}
	// status.sh looks for this in the last 3 lines of the log.
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if last := strings.Join(lines[max(0, len(lines)-3):], "\n"); !strings.Contains(last, "site returned 403") {
		t.Fatalf("last 3 lines must name the 403:\n%s", last)
	}
}

func TestUpdateAll_DomainFlagNeedsOneKind(t *testing.T) {
	for _, args := range [][]string{
		{"--domain", "new.example.com"},
		{"--kind", "source,comicservice", "--domain", "new.example.com"},
	} {
		dir := t.TempDir()
		var code int
		stderr := captureStderr(t, func() { code = runUpdateAll(append([]string{"--out", dir}, args...)) })
		if code != 2 || !strings.Contains(stderr, "--domain needs exactly one --kind") {
			t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	dir := t.TempDir()
	if code := runUpdateAll([]string{"--out", dir, "--kind", "source", "--domain", "new.example.com"}); code != 0 {
		t.Fatalf("--kind source --domain: exit %d, want 0 on an empty registry", code)
	}
}

func TestUpdateAll_UnknownKindRejected(t *testing.T) {
	var code int
	stderr := captureStderr(t, func() { code = runUpdateAll([]string{"--out", t.TempDir(), "--kind", "nope"}) })
	if code != 2 || !strings.Contains(stderr, "nope") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestStoppedHints(t *testing.T) {
	cs := siteresolve.KindComicService
	cases := []struct {
		name string
		s    pipeline.StoppedGroup
		want []string
	}{
		{"token", pipeline.StoppedGroup{Kind: cs, Host: "x.example.com", Cause: fetcher.ErrCloudflareExpired},
			[]string{`run "downloader set-token x.example.com <value>"`}},
		{"domain move needs token", pipeline.StoppedGroup{Kind: cs, Host: "x.example.com", Cause: fetcher.ErrCloudflareExpired, NewHost: "new.example.com"},
			[]string{`run "downloader set-token new.example.com <value>"`, "re-run with --kind comicservice --domain new.example.com"}},
		{"domain moved", pipeline.StoppedGroup{Kind: cs, Host: "x.example.com", Cause: fmt.Errorf("%w: no such host", pipeline.ErrDomainMoved)},
			[]string{"re-run with --kind comicservice --domain <newhost>"}},
		{"user agent", pipeline.StoppedGroup{Kind: cs, Host: "x.example.com", Cause: pipeline.ErrUserAgentConflict},
			[]string{"x.example.com", "run with --kind"}},
	}
	for _, tc := range cases {
		got := strings.Join(stoppedHints(tc.s), "\n")
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: hints missing %q:\n%s", tc.name, w, got)
			}
		}
	}
}

// withStdin feeds input to os.Stdin for the rest of the test.
func withStdin(t *testing.T, input string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	orig := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = orig; f.Close() })
}

// sourceRegistry saves a registry of source entries in a new root.
func sourceRegistry(t *testing.T, urls map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	for n, u := range urls {
		reg.Upsert(n, u)
	}
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	return dir
}

// status.sh reads the last 3 lines of the log for "site returned 403",
// so a token stop prints after every other stop, whatever the order the
// groups stopped in.
func TestUpdateAll_TokenStopsPrintLast(t *testing.T) {
	dir := sourceRegistry(t, map[string]string{
		"A": "https://a.example.com/truyen-tranh/a",
		"B": "https://b.example.com/truyen-tranh/b",
	})
	useFetcher(t, hostErrFetcher{errByHost: map[string]error{
		"a.example.com": fmt.Errorf("fetch: %w", fetcher.ErrCloudflareExpired),
		"b.example.com": &net.DNSError{Err: "no such host", Name: "b.example.com"},
	}})
	withStdin(t, "\n")
	var code int
	out := captureOutput(t, func() { code = runUpdateAll([]string{"--out", dir}) })
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.Contains(last, "a.example.com") || !strings.Contains(last, "site returned 403") {
		t.Fatalf("last line must be the token stop, got %q\n%s", last, out)
	}
	moved, token := strings.Index(out, "b.example.com stopped"), strings.Index(out, "a.example.com stopped")
	if moved < 0 || token < 0 || moved > token {
		t.Fatalf("hints: the token stop must come after the domain-move stop:\n%s", out)
	}
	if !strings.Contains(out, "User-Agent heal is off") {
		t.Fatalf("a fetcher that cannot heal its User-Agent must say so:\n%s", out)
	}
}

const oneChapterSourcePage = `<!DOCTYPE html><html><body><div class="works-chapter-list">
<div class="works-chapter-item"><div class="name-chap"><a href="https://new.example.com/truyen-tranh/a-chap-1">Chapter 1</a></div></div>
</div></body></html>`

// --domain answers the first unreachable group of the kind only; a later
// unreachable group may be a different site, so it stops with the hint.
func TestUpdateAll_DomainFlagMovesFirstUnreachableGroupOnly(t *testing.T) {
	dir := sourceRegistry(t, map[string]string{
		"A": "https://a.example.com/truyen-tranh/a",
		"B": "https://b.example.com/truyen-tranh/b",
	})
	useFetcher(t, hostErrFetcher{errByHost: map[string]error{
		"a.example.com": &net.DNSError{Err: "no such host", Name: "a.example.com"},
		"b.example.com": &net.DNSError{Err: "no such host", Name: "b.example.com"},
	}, body: oneChapterSourcePage})
	var code int
	out := captureOutput(t, func() {
		code = runUpdateAll([]string{"--out", dir, "--kind", "source", "--domain", "new.example.com"})
	})
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, out)
	}
	reg, _ := registry.Load(dir)
	if e, _ := reg.Get("A"); e.URL != "https://new.example.com/truyen-tranh/a" {
		t.Fatalf("A = %s, want moved to the --domain host\n%s", e.URL, out)
	}
	if e, _ := reg.Get("B"); e.URL != "https://b.example.com/truyen-tranh/b" {
		t.Fatalf("B = %s, want left on its old host", e.URL)
	}
	if !strings.Contains(out, "source on b.example.com stopped") || !strings.Contains(out, "re-run with --kind source --domain <newhost>") {
		t.Fatalf("B must stop with the domain-move hint:\n%s", out)
	}
}
