package fetcher

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

// stubFetcher answers every request with err, or a fixed body.
type stubFetcher struct{ err error }

func (s stubFetcher) Get(context.Context, Request) (*Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &Response{Body: []byte("ok")}, nil
}

func (s stubFetcher) Post(context.Context, Request, url.Values) (*Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &Response{Body: []byte("ok")}, nil
}

// A 403 from a site the cookie is not for is that site's refusal: the
// wrapper replaces the Cloudflare error so no caller reads it as expiry.
func TestForbiddenAsRefusal_Replaces403(t *testing.T) {
	f := ForbiddenAsRefusal(stubFetcher{err: ErrCloudflareExpired})
	const u = "https://example.com/manga/sample-manga/tap-1/01.jpg"
	_, gerr := f.Get(context.Background(), Request{URL: u})
	_, perr := f.Post(context.Background(), Request{URL: u}, nil)
	for name, err := range map[string]error{"Get": gerr, "Post": perr} {
		if !errors.Is(err, ErrSiteRefused) {
			t.Errorf("%s: err = %v, want ErrSiteRefused", name, err)
		}
		if errors.Is(err, ErrCloudflareExpired) {
			t.Errorf("%s: err = %v must not read as Cloudflare expiry", name, err)
		}
		if err != nil && !strings.Contains(err.Error(), u) {
			t.Errorf("%s: err %q does not name the URL", name, err)
		}
	}
}

func TestForbiddenAsRefusal_PassesOtherResults(t *testing.T) {
	boom := errors.New("boom")
	if _, err := ForbiddenAsRefusal(stubFetcher{err: boom}).Get(context.Background(), Request{URL: "https://example.com/"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom unchanged", err)
	}
	resp, err := ForbiddenAsRefusal(stubFetcher{}).Get(context.Background(), Request{URL: "https://example.com/"})
	if err != nil || string(resp.Body) != "ok" {
		t.Fatalf("resp, err = %v, %v; want the inner response", resp, err)
	}
}
