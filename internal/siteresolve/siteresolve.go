// Package siteresolve turns a registry entry's site kind into the
// adapter that reads that kind of site, plus what the pipeline needs to
// know about it (whether it has comments, extra tool checks).
package siteresolve

import (
	"fmt"
	"log"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/site/comicservice"
	"github.com/anhpham/downloader/internal/site/madara"
	sourcesite "github.com/anhpham/downloader/internal/site/source"
)

// Kind names the platform a site runs on, never its host.
type Kind string

// KindSource is the original source site. A registry entry with no
// kind is this one, so entries written before kinds existed need no
// migration.
const KindSource Kind = "source"

// KindMadara is any site on the WordPress "Madara" manga theme. Its
// chapters are page images or Google Drive PDFs, and it has no comments
// page this tool can read.
const KindMadara Kind = "madara"

// KindComicService is any site on the "ComicService.asmx" comic
// platform. It has no comments this tool reads, and its pages need that
// host's own cf_clearance, so a 403 from its page host is the token
// expiring; its image CDN's 403 is a refusal.
const KindComicService Kind = "comicservice"

// ForbiddenPolicy says what a 403 during a run means for a kind.
type ForbiddenPolicy int

const (
	// ForbiddenExpiry reads every 403 as the cf_clearance token
	// expiring, image hosts on other domains included: the source's
	// images need its token too. It is the zero value.
	ForbiddenExpiry ForbiddenPolicy = iota
	// ForbiddenPageHost reads a 403 from the registrable domain of the
	// title's page URL as that site's token expiring, and a 403 from
	// any other host (its image CDN) as a refusal.
	ForbiddenPageHost
	// ForbiddenRefusal reads every 403 as the site refusing: no token
	// is for it.
	ForbiddenRefusal
)

func (p ForbiddenPolicy) String() string {
	switch p {
	case ForbiddenExpiry:
		return "expiry"
	case ForbiddenPageHost:
		return "page-host"
	case ForbiddenRefusal:
		return "refusal"
	default:
		return fmt.Sprintf("ForbiddenPolicy(%d)", int(p))
	}
}

// Adapter is everything a run needs that differs between kinds of site.
type Adapter struct {
	Site site.Site
	Kind Kind
	// NoComments is set when the site has no comments page to scrape.
	// The zero value keeps comments on.
	NoComments bool
	// Preflight checks for any tools the site needs beyond the AVIF
	// encoder, once before downloading pages. nil means none.
	Preflight func() error
	// Forbidden says what a 403 means on this kind. The zero value
	// keeps the source's reading: every 403 is token expiry.
	Forbidden ForbiddenPolicy
}

// For returns the adapter for kind, reading through f. logger, when
// set, receives the adapter's notes (such as chapter links the list
// parser numbered by position or dropped). An unknown kind is an error,
// never a silent fallback to another site's parser.
func For(kind Kind, f fetcher.Fetcher, logger *log.Logger) (Adapter, error) {
	switch {
	case IsSource(kind):
		return Adapter{Site: &sourcesite.Site{Fetcher: f}, Kind: KindSource}, nil
	case kind == KindMadara:
		return Adapter{
			Site:       &madara.Site{Fetcher: f, Logger: logger},
			Kind:       KindMadara,
			NoComments: true,
			Preflight:  pdfpages.CheckTools,
			Forbidden:  ForbiddenRefusal,
		}, nil
	case kind == KindComicService:
		return Adapter{
			Site:       &comicservice.Site{Fetcher: f, Logger: logger},
			Kind:       KindComicService,
			NoComments: true,
			Forbidden:  ForbiddenPageHost,
		}, nil
	default:
		return Adapter{}, fmt.Errorf("unknown site kind %q", kind)
	}
}

// IsSource reports whether kind is the original source site.
func IsSource(kind Kind) bool {
	return kind == "" || kind == KindSource
}

// Stored is the value to keep in a registry entry for kind: empty for
// the original source, so the field is omitted as it always was.
func Stored(kind Kind) string {
	if IsSource(kind) {
		return ""
	}
	return string(kind)
}
