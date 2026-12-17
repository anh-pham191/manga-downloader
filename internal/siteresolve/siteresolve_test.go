package siteresolve

import (
	"context"
	"net/url"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	sourcesite "github.com/anhpham/downloader/internal/site/source"
)

type nopFetcher struct{}

func (nopFetcher) Get(context.Context, fetcher.Request) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}
func (nopFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{}, nil
}

func TestFor_SourceKinds(t *testing.T) {
	for _, k := range []Kind{"", KindSource} {
		a, err := For(k, nopFetcher{}, nil)
		if err != nil {
			t.Fatalf("For(%q): %v", k, err)
		}
		s, ok := a.Site.(*sourcesite.Site)
		if !ok {
			t.Fatalf("For(%q).Site = %T, want *source.Site", k, a.Site)
		}
		if s.Fetcher == nil {
			t.Fatalf("For(%q): site has no fetcher", k)
		}
		if a.Kind != KindSource {
			t.Errorf("For(%q).Kind = %q, want %q", k, a.Kind, KindSource)
		}
		if a.NoComments {
			t.Errorf("For(%q): the source site has comments", k)
		}
		if a.Preflight != nil {
			t.Errorf("For(%q): the source site needs no extra preflight", k)
		}
	}
}

func TestFor_UnknownKindIsError(t *testing.T) {
	if _, err := For("no-such-kind", nopFetcher{}, nil); err == nil {
		t.Fatal("want an error for an unknown kind")
	}
}

func TestIsSource(t *testing.T) {
	cases := map[Kind]bool{"": true, KindSource: true, "other": false}
	for k, want := range cases {
		if got := IsSource(k); got != want {
			t.Errorf("IsSource(%q) = %v, want %v", k, got, want)
		}
	}
}

func TestStored(t *testing.T) {
	if got := Stored(KindSource); got != "" {
		t.Errorf("Stored(source) = %q, want empty", got)
	}
	if got := Stored(""); got != "" {
		t.Errorf("Stored(\"\") = %q, want empty", got)
	}
	if got := Stored("other"); got != "other" {
		t.Errorf("Stored(other) = %q, want other", got)
	}
}
