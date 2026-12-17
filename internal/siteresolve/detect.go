package siteresolve

import (
	"context"
	"fmt"
	"log"
	"regexp"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
)

// madaraClass matches a class attribute holding a token that starts
// with "wp-manga", which the theme puts on the body and its containers.
var madaraClass = regexp.MustCompile(`class\s*=\s*["'][^"']*\bwp-manga`)

// Detect names the kind of site a manga page belongs to. Anything that
// is not recognisably another platform is the original source site.
func Detect(html []byte) Kind {
	if madaraClass.Match(html) {
		return KindMadara
	}
	return KindSource
}

// Resolve gives the adapter for the manga at mangaURL stored under
// name. A registry entry with the same URL settles the kind with no
// request; otherwise the page is fetched once and its kind detected, so
// a first sync, or a URL that differs from the registered one, never
// runs with another kind's parser. A failed fetch is an error. logger is
// passed to For.
func Resolve(ctx context.Context, f fetcher.Fetcher, logger *log.Logger, reg *registry.Registry, name, mangaURL string) (Adapter, error) {
	if reg != nil {
		if e, ok := reg.Get(name); ok && e.URL == mangaURL {
			return For(Kind(e.Kind), f, logger)
		}
	}
	resp, err := f.Get(ctx, fetcher.Request{URL: mangaURL})
	if err != nil {
		return Adapter{}, fmt.Errorf("detect site kind: %w", err)
	}
	var body []byte
	if resp != nil {
		body = resp.Body
	}
	return For(Detect(body), f, logger)
}
