package siteresolve

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/site/madara"
)

const madaraPage = `<!DOCTYPE html><html><head>
<script>var manga = {"ajax_url":"https:\/\/example.com\/wp-admin\/admin-ajax.php","manga_id":"123"};</script>
</head><body class="wp-manga-template-default single single-wp-manga">
<div class="profile-manga"><h1>Sample Manga</h1></div></body></html>`

const plainPage = `<!DOCTYPE html><html><head><title>Sample Manga</title></head>
<body><div class="works-chapter-list"><a href="https://example.com/sample-manga-chap-1">1</a></div></body></html>`

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		name string
		html string
		want Kind
	}{
		{"madara page", madaraPage, KindMadara},
		{"plain page", plainPage, KindSource},
		{"empty", "", KindSource},
		{"manga_id alone is not enough", `<script>{"manga_id":"1"}</script>`, KindSource},
		{"wp-manga in text, not a class", `<p>about wp-manga themes</p>`, KindSource},
	} {
		if got := Detect([]byte(tc.html)); got != tc.want {
			t.Errorf("%s: Detect = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFor_Madara(t *testing.T) {
	a, err := For(KindMadara, nopFetcher{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := a.Site.(*madara.Site)
	if !ok || s.Fetcher == nil {
		t.Fatalf("Site = %T (%+v), want *madara.Site with a fetcher", a.Site, a.Site)
	}
	if a.Kind != KindMadara || !a.NoComments || a.Preflight == nil {
		t.Fatalf("adapter = %+v, want madara kind, no comments and a tools preflight", a)
	}
	if Stored(KindMadara) != "madara" {
		t.Fatalf("Stored(madara) = %q", Stored(KindMadara))
	}
}

// pageFetcher answers every GET with body and counts the calls.
type pageFetcher struct {
	body string
	err  error
	gets []string
}

func (f *pageFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.gets = append(f.gets, req.URL)
	if f.err != nil {
		return nil, f.err
	}
	return &fetcher.Response{Body: []byte(f.body)}, nil
}

func (f *pageFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return nil, errors.New("unexpected POST")
}

func TestResolve(t *testing.T) {
	const u = "https://example.com/manga/sample-manga/"
	newReg := func(t *testing.T) *registry.Registry {
		reg, err := registry.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}

	t.Run("registered with the same URL uses the stored kind and fetches nothing", func(t *testing.T) {
		reg := newReg(t)
		reg.Upsert("sample", u)
		reg.SetKind("sample", "madara")
		f := &pageFetcher{body: plainPage}
		a, err := Resolve(context.Background(), f, nil, reg, "sample", u)
		if err != nil || a.Kind != KindMadara {
			t.Fatalf("Resolve = %+v, %v; want madara", a, err)
		}
		if len(f.gets) != 0 {
			t.Fatalf("fetched %v, want no request", f.gets)
		}
	})

	t.Run("unregistered name detects from one GET of the page", func(t *testing.T) {
		f := &pageFetcher{body: madaraPage}
		a, err := Resolve(context.Background(), f, nil, newReg(t), "sample", u)
		if err != nil || a.Kind != KindMadara {
			t.Fatalf("Resolve = %+v, %v; want madara", a, err)
		}
		if len(f.gets) != 1 || f.gets[0] != u {
			t.Fatalf("gets = %v, want one GET of %s", f.gets, u)
		}
	})

	t.Run("nil registry detects", func(t *testing.T) {
		f := &pageFetcher{body: plainPage}
		a, err := Resolve(context.Background(), f, nil, nil, "sample", u)
		if err != nil || a.Kind != KindSource || len(f.gets) != 1 {
			t.Fatalf("Resolve = %+v, %v, gets %v; want source after one GET", a, err, f.gets)
		}
	})

	t.Run("registered under another URL detects again", func(t *testing.T) {
		reg := newReg(t)
		reg.Upsert("sample", "https://example.com/other/")
		f := &pageFetcher{body: madaraPage}
		a, err := Resolve(context.Background(), f, nil, reg, "sample", u)
		if err != nil || a.Kind != KindMadara || len(f.gets) != 1 {
			t.Fatalf("Resolve = %+v, %v, gets %v; want madara after one GET", a, err, f.gets)
		}
	})

	t.Run("a failed GET is an error, never a guess", func(t *testing.T) {
		f := &pageFetcher{err: fetcher.ErrCloudflareExpired}
		_, err := Resolve(context.Background(), f, nil, nil, "sample", u)
		if !errors.Is(err, fetcher.ErrCloudflareExpired) {
			t.Fatalf("err = %v, want the fetch error wrapped", err)
		}
	})

	t.Run("a stored unknown kind is an error", func(t *testing.T) {
		reg := newReg(t)
		reg.Upsert("sample", u)
		reg.SetKind("sample", "no-such-kind")
		if _, err := Resolve(context.Background(), &pageFetcher{}, nil, reg, "sample", u); err == nil {
			t.Fatal("want an error")
		}
	})
}
