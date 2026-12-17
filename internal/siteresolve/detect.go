package siteresolve

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
)

// madaraClass matches a class attribute holding a token that starts
// with "wp-manga", which the theme puts on the body and its containers.
var madaraClass = regexp.MustCompile(`class\s*=\s*["'][^"']*\bwp-manga`)

// comicServiceVar matches the script assignment of gOpts.comicId, which
// the platform puts on its title and chapter pages. ComicService.asmx
// itself never appears in page HTML.
var comicServiceVar = regexp.MustCompile(`\bgOpts\.comicId\s*=`)

// Detect names the kind of site a manga page belongs to. Anything that
// is not recognisably another platform is the original source site.
func Detect(html []byte) Kind {
	if madaraClass.Match(html) {
		return KindMadara
	}
	if comicServiceVar.Match(html) {
		return KindComicService
	}
	return KindSource
}

// Resolve gives the adapter for the manga at mangaURL stored under
// name. A registry entry with the same URL settles the kind with no
// request; otherwise the page is fetched once and its kind detected, so
// a first sync, or a URL that differs from the registered one, never
// runs with another kind's parser. A failed fetch is an error. logger is
// passed to For.
//
// A 403 on that GET could be any Cloudflare site's missing or expired
// token, so it is returned through ForbiddenBeforeKind, naming the host.
func Resolve(ctx context.Context, f fetcher.Fetcher, logger *log.Logger, reg *registry.Registry, name, mangaURL string) (Adapter, error) {
	if kind, ok := Known(reg, name, mangaURL); ok {
		return For(kind, f, logger)
	}
	resp, err := f.Get(ctx, fetcher.Request{URL: mangaURL})
	if errors.Is(err, fetcher.ErrCloudflareExpired) {
		return Adapter{}, ForbiddenBeforeKind(mangaURL, err)
	}
	if err != nil {
		return Adapter{}, fmt.Errorf("detect site kind: %w", err)
	}
	var body []byte
	if resp != nil {
		body = resp.Body
	}
	return For(Detect(body), f, logger)
}

// ForbiddenBeforeKind wraps err, a 403 on mangaURL before its kind is
// known, with the host and the two ways forward: that host's token, or
// a kind given by hand. The result still wraps err.
func ForbiddenBeforeKind(mangaURL string, err error) error {
	host := mangaURL
	if u, perr := url.Parse(mangaURL); perr == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return fmt.Errorf("%s refused the request (403): set its token with \"downloader set-token %s <value>\", or register it with --kind: %w", host, host, err)
}

// Known reports the kind the registry holds for name when its entry has
// exactly mangaURL; ok is false otherwise, and for a nil registry. The
// source kind is returned as KindSource.
func Known(reg *registry.Registry, name, mangaURL string) (Kind, bool) {
	if reg == nil {
		return "", false
	}
	e, ok := reg.Get(name)
	if !ok || e.URL != mangaURL {
		return "", false
	}
	if IsSource(Kind(e.Kind)) {
		return KindSource, true
	}
	return Kind(e.Kind), true
}
