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

// ForbiddenAsRefusal wraps f so a 403 reads as ErrSiteRefused. A run on
// a site other than the original source reads through it: the real
// fetcher reports every 403 as ErrCloudflareExpired, which there would
// abort chapters and ask for a cookie that cannot help.
func ForbiddenAsRefusal(f Fetcher) Fetcher {
	return refusalFetcher{f}
}

type refusalFetcher struct{ inner Fetcher }

func (r refusalFetcher) Get(ctx context.Context, req Request) (*Response, error) {
	resp, err := r.inner.Get(ctx, req)
	return resp, AsRefusal(err, req.URL)
}

func (r refusalFetcher) Post(ctx context.Context, req Request, form url.Values) (*Response, error) {
	resp, err := r.inner.Post(ctx, req, form)
	return resp, AsRefusal(err, "POST "+req.URL)
}
