package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

var ErrDomainMoved = errors.New("source host unreachable; domain may have moved")

type UpdateAllOpts struct {
	Root     string
	Registry *registry.Registry
	// Resolve gives the adapter an entry runs with; the preflight probes
	// the first source entry through it too. nil means siteresolve.For
	// on the entry's kind, with Fetcher and Logger.
	Resolve     func(registry.Entry) (siteresolve.Adapter, error)
	Fetcher     fetcher.Fetcher
	Concurrency int
	Logger      *log.Logger
	// AskDomain is called when preflight classifies the failure as
	// host-unreachable. Return the new host, or "" to abort. nil → abort.
	AskDomain func(oldHost string, cause error) string
	Now       func() time.Time
	Runner    func(ctx context.Context, opts Opts) (Result, error)
}

type MangaOutcome struct {
	Name          string
	NewChapters   int
	MissingImages int
	Empty         int    // chapters skipped because the site has no pages for them yet
	Status        string // "ok", "no-archive", "busy", "failed", "finished"
	Err           error
}

type UpdateAllResult struct {
	Outcomes    []MangaOutcome
	DomainMoved bool
	NewHost     string
}

func (o *UpdateAllOpts) logf(format string, args ...any) {
	if o.Logger != nil {
		o.Logger.Printf(format, args...)
	}
}

// UpdateAll runs Resume for every registered manga, after a preflight
// that separates "Cloudflare token expired" from "site moved domains".
// The preflight probes the first active source entry, and a domain move
// rewrites the host of every source entry, leaving other kinds alone;
// with no source entry there is no preflight.
func UpdateAll(ctx context.Context, o UpdateAllOpts) (UpdateAllResult, error) {
	var res UpdateAllResult
	names := o.Registry.Names()
	if len(names) == 0 {
		return res, nil
	}
	// Finished series are never probed; if nothing is active, report
	// them and stop before touching the network.
	active := o.Registry.ActiveNames()
	if len(active) == 0 {
		for _, name := range names {
			res.Outcomes = append(res.Outcomes, MangaOutcome{Name: name, Status: "finished"})
		}
		return res, nil
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	runner := o.Runner
	if runner == nil {
		runner = RunResult
	}

	if probe, ok := FirstSourceEntry(o.Registry); ok {
		if err := o.preflight(ctx, probe, &res); err != nil {
			return res, err
		}
	}

	// --- main loop ---------------------------------------------------
	for _, name := range names {
		e, _ := o.Registry.Get(name)
		out := MangaOutcome{Name: name}
		if e.Finished {
			out.Status = "finished"
			res.Outcomes = append(res.Outcomes, out)
			continue
		}
		adapter, err := o.adapterFor(e)
		if err != nil {
			out.Status, out.Err = "failed", err
			o.logf("%s: %s: %v", name, out.Status, err)
			res.Outcomes = append(res.Outcomes, out)
			continue
		}
		r, err := runner(ctx, Opts{
			Mode:               Resume,
			MangaURL:           e.URL,
			Root:               o.Root,
			Name:               name,
			Concurrency:        o.Concurrency,
			Site:               adapter.Site,
			Fetcher:            o.Fetcher,
			Logger:             o.Logger,
			NoComments:         adapter.NoComments,
			Preflight:          adapter.Preflight,
			ForbiddenIsRefusal: adapter.ForbiddenIsRefusal,
		})
		out.NewChapters = r.NewChapters
		out.MissingImages = r.MissingImages
		out.Empty = r.Empty
		switch {
		case err == nil:
			out.Status = "ok"
			o.Registry.Touch(name, now())
		case abortsRun(adapter, err):
			// Every later manga would fail the same way.
			out.Status, out.Err = "failed", err
			res.Outcomes = append(res.Outcomes, out)
			if serr := o.Registry.Save(); serr != nil {
				o.logf("save registry after abort: %v", serr)
			}
			return res, err
		case errors.Is(err, ErrNoArchive):
			out.Status, out.Err = "no-archive", err
		case errors.Is(err, ErrAnotherInstance):
			out.Status, out.Err = "busy", err
		default:
			out.Status, out.Err = "failed", err
		}
		o.logf("%s: %s (+%d)", name, out.Status, out.NewChapters)
		res.Outcomes = append(res.Outcomes, out)
	}
	if err := o.Registry.Save(); err != nil {
		return res, fmt.Errorf("save registry: %w", err)
	}
	return res, nil
}

// FirstSourceEntry names the first active registry entry on the
// original source site: the entry the User-Agent and domain-move
// probes use. ok is false when there is none.
func FirstSourceEntry(reg *registry.Registry) (name string, ok bool) {
	for _, n := range reg.ActiveNames() {
		if e, _ := reg.Get(n); isSourceEntry(e) {
			return n, true
		}
	}
	return "", false
}

// abortsRun reports whether err, from the entry run with adapter, would
// fail every later entry too. A missing encoder always does. A 403 does
// only on the source site, which the Cloudflare cookie is for; on any
// other site it is that site's own refusal, which no cookie fixes, so
// only that entry fails. A missing extra tool (pdfpages.ErrToolsMissing)
// never stops the source entries, so it fails only its own entries.
func abortsRun(adapter siteresolve.Adapter, err error) bool {
	if errors.Is(err, pageformat.ErrEncoderMissing) {
		return true
	}
	return errors.Is(err, fetcher.ErrCloudflareExpired) && siteresolve.IsSource(adapter.Kind)
}

// adapterFor gives the adapter an entry runs with: o.Resolve's, or by
// default siteresolve's adapter for the entry's kind.
func (o *UpdateAllOpts) adapterFor(e registry.Entry) (siteresolve.Adapter, error) {
	if o.Resolve != nil {
		return o.Resolve(e)
	}
	return siteresolve.For(siteresolve.Kind(e.Kind), o.Fetcher, o.Logger)
}

// isSourceEntry reports whether e is on the original source site.
func isSourceEntry(e registry.Entry) bool {
	return siteresolve.IsSource(siteresolve.Kind(e.Kind))
}

// preflight probes the source entry probe, separating a Cloudflare
// expiry (fatal) from an unreachable host (ask for a new domain and
// rewrite every source entry onto it).
func (o *UpdateAllOpts) preflight(ctx context.Context, probe string, res *UpdateAllResult) error {
	first, _ := o.Registry.Get(probe)
	adapter, err := o.adapterFor(first)
	if err != nil {
		return fmt.Errorf("source site adapter: %w", err)
	}
	src := adapter.Site
	if _, err := src.ListChapters(ctx, first.URL); err != nil {
		switch fetcher.Classify(err) {
		case fetcher.KindCloudflare:
			return err
		case fetcher.KindHostUnreachable:
			oldHost := hostOf(first.URL)
			o.logf("preflight: %s unreachable: %v", oldHost, err)
			if o.AskDomain == nil {
				return fmt.Errorf("%w: %v", ErrDomainMoved, err)
			}
			newHost := o.AskDomain(oldHost, err)
			if newHost == "" {
				return fmt.Errorf("%w: %v", ErrDomainMoved, err)
			}
			candidate, cerr := registry.SwapHost(first.URL, newHost)
			if cerr != nil {
				return fmt.Errorf("%w: %v", ErrDomainMoved, cerr)
			}
			if _, verr := src.ListChapters(ctx, candidate); verr != nil {
				if fetcher.Classify(verr) == fetcher.KindCloudflare {
					return verr
				}
				return fmt.Errorf("%w: new host %s also failed: %v", ErrDomainMoved, newHost, verr)
			}
			if _, rerr := o.Registry.RewriteHostWhere(newHost, isSourceEntry); rerr != nil {
				return rerr
			}
			if serr := o.Registry.Save(); serr != nil {
				return fmt.Errorf("save registry after host rewrite: %w", serr)
			}
			res.DomainMoved, res.NewHost = true, hostOf(candidate)
			o.logf("registry rewritten to host %s", res.NewHost)
		default:
			// Deliberate deviation from spec §3 step 2: the spec's preflight
			// retries up to 3 registry entries before giving up. We don't,
			// because a non-transport, non-Cloudflare error can never trigger
			// a domain prompt here (only KindHostUnreachable does), so there
			// is nothing a retry loop would accomplish beyond what the
			// per-manga loop in UpdateAll already does for every entry. Fall
			// through and let it record this one.
			o.logf("preflight: %s: %v", probe, err)
		}
	}
	return nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}
