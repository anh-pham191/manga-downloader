package fetcher

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

// ErrSiteRefused is a 403 from a site the cf_clearance cookie is not
// for. No new cookie fixes it, so it is never ErrCloudflareExpired.
var ErrSiteRefused = errors.New("site refused the request (HTTP 403)")

// AsRefusal replaces a Cloudflare-expiry error with ErrSiteRefused,
// naming what was refused, and returns any other error unchanged. It
// replaces rather than wraps, so errors.Is(err, ErrCloudflareExpired)
// is false afterwards.
func AsRefusal(err error, what string) error {
	if !errors.Is(err, ErrCloudflareExpired) {
		return err
	}
	if what == "" {
		return ErrSiteRefused
	}
	return fmt.Errorf("%s: %w", what, ErrSiteRefused)
}

// ForbiddenAsRefusal wraps f so every 403 reads as ErrSiteRefused. A
// run on a site the cf_clearance cookie is not for reads through it:
// the real fetcher reports every 403 as ErrCloudflareExpired, which
// there would abort chapters and ask for a token that cannot help.
func ForbiddenAsRefusal(f Fetcher) Fetcher {
	return refusalFetcher{inner: f, refuses: func(string) bool { return true }}
}

// ForbiddenOffHost wraps f so a 403 from any registrable domain other
// than pageDomain reads as ErrSiteRefused, and one from pageDomain stays
// ErrCloudflareExpired. A site whose pages need their own cf_clearance
// but whose images come from a CDN reads through it: the CDN's 403 is
// one refused image, the page host's is that site's token expiring.
func ForbiddenOffHost(f Fetcher, pageDomain string) Fetcher {
	return refusalFetcher{inner: f, refuses: func(u string) bool { return DomainOf(u) != pageDomain }}
}

type refusalFetcher struct {
	inner   Fetcher
	refuses func(url string) bool
}

func (r refusalFetcher) Get(ctx context.Context, req Request) (*Response, error) {
	resp, err := r.inner.Get(ctx, req)
	if r.refuses(req.URL) {
		err = AsRefusal(err, req.URL)
	}
	return resp, err
}

func (r refusalFetcher) Post(ctx context.Context, req Request, form url.Values) (*Response, error) {
	resp, err := r.inner.Post(ctx, req, form)
	if r.refuses(req.URL) {
		err = AsRefusal(err, "POST "+req.URL)
	}
	return resp, err
}
