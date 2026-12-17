package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

func TestForbiddenHint(t *testing.T) {
	const cookies = "/tmp/cookies.json"
	if h := forbiddenHint(fmt.Errorf("list chapters: %w", fetcher.ErrCloudflareExpired), cookies); !strings.Contains(h, "refresh cf_clearance in "+cookies) {
		t.Errorf("expiry hint = %q, want the refresh instruction", h)
	}
	h := forbiddenHint(fmt.Errorf("list chapters: %w", fetcher.ErrSiteRefused), cookies)
	if strings.Contains(h, "refresh cf_clearance") || !strings.Contains(h, "site refused") {
		t.Errorf("refusal hint = %q, want a refusal message with no cookie refresh", h)
	}
	if h := forbiddenHint(errors.New("boom"), cookies); h != "" {
		t.Errorf("hint for another error = %q, want none", h)
	}
}

// The User-Agent probe is for the source site's cookie: a manga the
// registry already knows to be another kind is not probed.
func TestProbesUserAgent(t *testing.T) {
	const u = "https://example.com/manga/sample-manga/"
	reg, err := registry.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert("m", u)
	reg.SetKind("m", string(siteresolve.KindMadara))
	reg.Upsert("s", u+"s")
	for _, c := range []struct {
		reg   *registry.Registry
		name  string
		url   string
		probe bool
	}{
		{reg, "m", u, false},
		{reg, "s", u + "s", true},
		{reg, "new", u, true},
		{nil, "m", u, true},
	} {
		if got := probesUserAgent(c.reg, c.name, c.url); got != c.probe {
			t.Errorf("probesUserAgent(%q, %q) = %v, want %v", c.name, c.url, got, c.probe)
		}
	}
}
