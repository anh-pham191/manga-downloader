package main

import (
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"

	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

const sampleURL = "https://example.com/manga/sample-manga"

func TestRunRegister_KindSourceIsStoredEmpty(t *testing.T) {
	dir := t.TempDir()
	captureStderr(t, func() {
		if code := runRegister([]string{"--out", dir, "--kind", "source", "Sample Manga", sampleURL}); code != 0 {
			t.Fatalf("exit %d", code)
		}
	})
	reg, _ := registry.Load(dir)
	if e, ok := reg.Get("Sample Manga"); !ok || e.Kind != "" {
		t.Fatalf("entry = %+v ok=%v, want empty kind", e, ok)
	}
}

func TestRunRegister_UnknownKindRejected(t *testing.T) {
	dir := t.TempDir()
	var code int
	captureStderr(t, func() {
		code = runRegister([]string{"--out", dir, "--kind", "no-such-kind", "Sample Manga", sampleURL})
	})
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	reg, _ := registry.Load(dir)
	if _, ok := reg.Get("Sample Manga"); ok {
		t.Fatal("nothing must be registered for an unknown kind")
	}
}

// Registering a new URL for an existing entry replaces its kind with
// the one detected from the new page; the old URL's kind is never kept.
func TestRunRegister_NewURLReplacesKind(t *testing.T) {
	for _, tc := range []struct {
		page, want string
	}{
		{madaraMangaPage, "madara"},
		{plainSourcePage, ""},
	} {
		dir := t.TempDir()
		reg, _ := registry.Load(dir)
		reg.Upsert("Sample Manga", sampleURL)
		reg.SetKind("Sample Manga", "other")
		if err := reg.Save(); err != nil {
			t.Fatal(err)
		}
		f := &pageFetcher{body: tc.page}
		useFetcher(t, f)
		captureStderr(t, func() {
			if code := runRegister([]string{"--out", dir, "Sample Manga", sampleURL + "-2"}); code != 0 {
				t.Fatalf("exit %d", code)
			}
		})
		reg, _ = registry.Load(dir)
		e, _ := reg.Get("Sample Manga")
		if e.Kind != tc.want || e.URL != sampleURL+"-2" {
			t.Fatalf("entry = %+v, want kind %q and the new URL", e, tc.want)
		}
		if len(f.gets) != 1 || f.gets[0] != sampleURL+"-2" {
			t.Fatalf("gets = %v, want one GET of the new URL", f.gets)
		}
	}
}

func TestRunRegister_DetectsKindOfNewEntry(t *testing.T) {
	dir := t.TempDir()
	f := &pageFetcher{body: madaraMangaPage}
	useFetcher(t, f)
	captureStderr(t, func() {
		if code := runRegister([]string{"--out", dir, "Sample Manga", sampleURL}); code != 0 {
			t.Fatalf("exit %d", code)
		}
	})
	reg, _ := registry.Load(dir)
	if e, _ := reg.Get("Sample Manga"); e.Kind != "madara" {
		t.Fatalf("entry = %+v, want madara detected", e)
	}
	if len(f.gets) != 1 {
		t.Fatalf("gets = %v, want one", f.gets)
	}
}

func TestRunRegister_SameURLKeepsKindWithoutRequest(t *testing.T) {
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	reg.Upsert("Sample Manga", sampleURL)
	reg.SetKind("Sample Manga", "madara")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	f := &pageFetcher{body: plainSourcePage}
	useFetcher(t, f)
	captureStderr(t, func() {
		if code := runRegister([]string{"--out", dir, "Sample Manga", sampleURL}); code != 0 {
			t.Fatalf("exit %d", code)
		}
	})
	reg, _ = registry.Load(dir)
	if e, _ := reg.Get("Sample Manga"); e.Kind != "madara" {
		t.Fatalf("entry = %+v, want the stored kind for the same URL", e)
	}
	if len(f.gets) != 0 {
		t.Fatalf("gets = %v, want none", f.gets)
	}
}

func TestRunRegister_GivenKindMakesNoRequest(t *testing.T) {
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	reg.Upsert("Sample Manga", sampleURL)
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	f := &pageFetcher{body: plainSourcePage}
	useFetcher(t, f)
	captureStderr(t, func() {
		if code := runRegister([]string{"--out", dir, "--kind", "madara", "Sample Manga", sampleURL + "-2"}); code != 0 {
			t.Fatalf("exit %d", code)
		}
	})
	reg, _ = registry.Load(dir)
	if e, _ := reg.Get("Sample Manga"); e.Kind != "madara" || e.URL != sampleURL+"-2" {
		t.Fatalf("entry = %+v, want the given kind and the new URL", e)
	}
	if len(f.gets) != 0 {
		t.Fatalf("gets = %v, want none", f.gets)
	}
}

func TestRunRegister_DetectionFailureRegistersNothing(t *testing.T) {
	dir := t.TempDir()
	useFetcher(t, &pageFetcher{err: fetcher.ErrCloudflareExpired})
	var code int
	captureStderr(t, func() {
		code = runRegister([]string{"--out", dir, "Sample Manga", sampleURL})
	})
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	reg, _ := registry.Load(dir)
	if _, ok := reg.Get("Sample Manga"); ok {
		t.Fatal("nothing must be registered when the kind cannot be detected")
	}
}

// A kind is only ever stored against the URL it was detected from: an
// existing entry under another URL keeps both its URL and its kind.
func TestRecordURL_ExistingEntryWithOtherURLKeepsKind(t *testing.T) {
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	reg.Upsert("Sample Manga", sampleURL)
	reg.SetKind("Sample Manga", "other")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	recordURL(dir, "Sample Manga", "https://example.com/elsewhere", siteresolve.KindMadara)
	reg, _ = registry.Load(dir)
	e, _ := reg.Get("Sample Manga")
	if e.Kind != "other" {
		t.Fatalf("kind = %q, want other kept", e.Kind)
	}
	if e.URL != sampleURL {
		t.Fatalf("an existing entry's URL must be kept, got %s", e.URL)
	}

	recordURL(dir, "New Sample", sampleURL+"-new", siteresolve.KindSource)
	reg, _ = registry.Load(dir)
	if n, ok := reg.Get("New Sample"); !ok || n.Kind != "" || n.URL != sampleURL+"-new" {
		t.Fatalf("new entry = %+v ok=%v", n, ok)
	}
}

func TestRecordURL_ExistingEntryWithSameURLGetsKind(t *testing.T) {
	dir := t.TempDir()
	reg, _ := registry.Load(dir)
	reg.Upsert("Sample Manga", sampleURL)
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	recordURL(dir, "Sample Manga", sampleURL, siteresolve.KindMadara)
	reg, _ = registry.Load(dir)
	if e, _ := reg.Get("Sample Manga"); e.Kind != "madara" || e.URL != sampleURL {
		t.Fatalf("entry = %+v, want madara kind on the same URL", e)
	}
}

func TestRecordRun_SetsKind(t *testing.T) {
	dir := t.TempDir()
	recordRun(dir, "Sample Manga", sampleURL, siteresolve.KindMadara)
	reg, _ := registry.Load(dir)
	e, ok := reg.Get("Sample Manga")
	if !ok || e.Kind != "madara" || e.URL != sampleURL || e.LastSynced.IsZero() {
		t.Fatalf("entry = %+v ok=%v, want madara kind, the URL and a sync time", e, ok)
	}
	recordRun(dir, "Sample Manga", sampleURL, siteresolve.KindSource)
	reg, _ = registry.Load(dir)
	if e, _ := reg.Get("Sample Manga"); e.Kind != "" {
		t.Fatalf("kind = %q, want empty for the source site", e.Kind)
	}
}
