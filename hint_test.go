package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

func TestForbiddenHint_NamesHost(t *testing.T) {
	const host = "sample.example.com"
	want := `sample.example.com: token expired or missing — run "downloader set-token sample.example.com <value>"`
	if h := forbiddenHint(fmt.Errorf("list chapters: %w", fetcher.ErrCloudflareExpired), host); h != want {
		t.Errorf("expiry hint = %q, want %q", h, want)
	}
	h := forbiddenHint(fmt.Errorf("list chapters: %w", fetcher.ErrSiteRefused), host)
	if strings.Contains(h, "set-token") || !strings.Contains(h, "site refused") {
		t.Errorf("refusal hint = %q, want a refusal message with no token step", h)
	}
	if h := forbiddenHint(errors.New("boom"), host); h != "" {
		t.Errorf("hint for another error = %q, want none", h)
	}
}

// The User-Agent probe is for kinds that read through a cf_clearance
// cookie: a manga the registry knows to be on a kind whose 403 is a
// refusal (Madara) is not probed.
func TestResolveAdapter_ProbesUserAgent(t *testing.T) {
	const u = "https://example.com/manga/sample-manga/"
	reg, err := registry.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert("m", u)
	reg.SetKind("m", string(siteresolve.KindMadara))
	reg.Upsert("s", u+"s")
	reg.Upsert("c", u+"c")
	reg.SetKind("c", string(siteresolve.KindComicService))
	for _, c := range []struct {
		reg   *registry.Registry
		name  string
		url   string
		probe bool
	}{
		{reg, "m", u, false},
		{reg, "s", u + "s", true},
		{reg, "c", u + "c", true},
		{reg, "new", u, true},
		{nil, "m", u, true},
	} {
		var calls int
		var w bytes.Buffer
		resolveAdapter(context.Background(), &w, &pageFetcher{}, healer(nil, &calls), "/tmp/cookies.json", c.reg, nil, c.name, c.url)
		if got := calls == 1; got != c.probe {
			t.Errorf("resolveAdapter(%q, %q) heal calls = %d, want probe %v", c.name, c.url, calls, c.probe)
		}
	}
}
