package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
)

const hostHint = `example.com refused the request (403): set its token with "downloader set-token example.com <value>", or register it with --kind`

func expired() error { return fmt.Errorf("get: %w", fetcher.ErrCloudflareExpired) }

func TestRunRegister_403NamesHost(t *testing.T) {
	dir := t.TempDir()
	useFetcher(t, &pageFetcher{err: expired()})
	var code int
	out := captureStderr(t, func() {
		code = runRegister([]string{"--out", dir, "Sample Manga", sampleURL})
	})
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(out, hostHint) {
		t.Errorf("stderr = %q, want the host-named hint", out)
	}
	if strings.Contains(out, "refresh cf_clearance") {
		t.Errorf("stderr = %q, want no cookie-file refresh line", out)
	}
}

// healer returns a fake User-Agent heal with the given error.
func healer(err error, calls *int) healFunc {
	return func(context.Context, string) (string, bool, error) {
		*calls++
		return "", false, err
	}
}

func TestResolveAdapter_403BeforeKindNamesHost(t *testing.T) {
	t.Run("heal ends in a 403", func(t *testing.T) {
		var calls int
		var w bytes.Buffer
		f := &pageFetcher{body: plainSourcePage}
		_, ok := resolveAdapter(context.Background(), &w, f, healer(expired(), &calls), "/tmp/cookies.json", nil, nil, "sample-manga", sampleURL)
		if ok || calls != 1 {
			t.Fatalf("ok = %v, heal calls %d; want a failure after one heal", ok, calls)
		}
		if !strings.Contains(w.String(), hostHint) || strings.Contains(w.String(), "refresh cf_clearance") {
			t.Errorf("output = %q, want the host-named hint only", w.String())
		}
		if len(f.gets) != 0 {
			t.Errorf("gets = %v, want no detection after a failed heal", f.gets)
		}
	})

	t.Run("detection GET is a 403", func(t *testing.T) {
		var calls int
		var w bytes.Buffer
		f := &pageFetcher{err: expired()}
		_, ok := resolveAdapter(context.Background(), &w, f, healer(nil, &calls), "/tmp/cookies.json", nil, nil, "sample-manga", sampleURL)
		if ok || calls != 1 {
			t.Fatalf("ok = %v, heal calls %d; want a failure after one heal", ok, calls)
		}
		if strings.Count(w.String(), "set-token") != 1 || !strings.Contains(w.String(), hostHint) || strings.Contains(w.String(), "refresh cf_clearance") {
			t.Errorf("output = %q, want the host-named hint once", w.String())
		}
	})

	t.Run("a registered source title gets its host's token hint", func(t *testing.T) {
		reg, err := registry.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		reg.Upsert("sample-manga", sampleURL)
		var calls int
		var w bytes.Buffer
		_, ok := resolveAdapter(context.Background(), &w, &pageFetcher{}, healer(expired(), &calls), "/tmp/cookies.json", reg, nil, "sample-manga", sampleURL)
		if ok {
			t.Fatal("want a failure")
		}
		want := `example.com: token expired or missing — run "downloader set-token example.com <value>"`
		if !strings.Contains(w.String(), want) || strings.Contains(w.String(), "--kind") {
			t.Errorf("output = %q, want the known title's token hint", w.String())
		}
	})

	t.Run("success resolves the detected kind", func(t *testing.T) {
		var calls int
		var w bytes.Buffer
		a, ok := resolveAdapter(context.Background(), &w, &pageFetcher{body: madaraMangaPage}, healer(nil, &calls), "/tmp/cookies.json", nil, nil, "sample-manga", sampleURL)
		if !ok || a.Kind != "madara" {
			t.Fatalf("adapter = %+v, ok %v; output %q", a, ok, w.String())
		}
	})
}
