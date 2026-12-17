package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// ErrDomainMoved is a group's stop cause when its host is unreachable
// and no usable new host was given.
var ErrDomainMoved = errors.New("host unreachable; domain may have moved")

// ErrUserAgentConflict is a group's stop cause when its token needs a
// different User-Agent from the one an earlier group in the run settled
// on. The cookie file holds one User-Agent, so the two cannot run
// together.
var ErrUserAgentConflict = errors.New("tokens from different Chrome versions — run with --kind")

// UserAgentHealer repairs the User-Agent a cf_clearance token is bound
// to (fetcher.HTTPFetcher).
type UserAgentHealer interface {
	HealUserAgent(ctx context.Context, probeURL string) (ua string, changed bool, err error)
	UserAgent() string
	SetUserAgent(ua string)
}

type UpdateAllOpts struct {
	Root     string
	Registry *registry.Registry
	// Kinds limits the run to entries of these kinds; nil runs every
	// kind. The empty kind is the original source.
	Kinds []siteresolve.Kind
	// Resolve gives the adapter an entry runs with; each group's probe
	// uses it too. nil means siteresolve.For on the entry's kind, with
	// Fetcher and Logger.
	Resolve     func(registry.Entry) (siteresolve.Adapter, error)
	Fetcher     fetcher.Fetcher
	Concurrency int
	Logger      *log.Logger
	// Healer repairs the User-Agent once per cookie group before any
	// entry runs; nil skips the repair. OnUserAgentHealed hears each
	// change it keeps, so the caller can save it.
	Healer            UserAgentHealer
	OnUserAgentHealed func(ua string)
	// AskDomain is called when a group's probe finds its host
	// unreachable. Return the new host, or "" to stop the group.
	// nil stops it.
	AskDomain func(kind siteresolve.Kind, oldHost string, cause error) string
	Now       func() time.Time
	Runner    func(ctx context.Context, opts Opts) (Result, error)
}

type MangaOutcome struct {
	Name          string
	NewChapters   int
	MissingImages int
	Empty         int    // chapters skipped because the site has no pages for them yet
	Status        string // "ok", "no-archive", "busy", "failed", "stopped", "finished"
	Err           error
}

// StoppedGroup is a (kind, host) group whose remaining entries did not
// run. Host is "" when the cause stops the whole kind (missing tools).
// NewHost is the domain-move candidate that answered 403: it needs its
// own token before the registry is moved onto it.
type StoppedGroup struct {
	Kind    siteresolve.Kind
	Host    string
	Cause   error
	NewHost string
}

// MovedHost records a domain move: entries of Kind on From now point
// at To.
type MovedHost struct {
	Kind     siteresolve.Kind
	From, To string
}

type UpdateAllResult struct {
	Outcomes []MangaOutcome
	Stopped  []StoppedGroup
	Moved    []MovedHost
}

func (o *UpdateAllOpts) logf(format string, args ...any) {
	if o.Logger != nil {
		o.Logger.Printf(format, args...)
	}
}

// UpdateAll runs Resume for every registered manga of o.Kinds. Before
// any entry runs, each (kind, host) group whose kind uses the cookie
// gets a User-Agent repair and a probe of its first active entry, which
// separates "token expired" from "host moved". A problem stops only its
// group. The run ends early with an error only on a missing encoder or
// a failure to save the registry (including after a domain-move
// rewrite).
func UpdateAll(ctx context.Context, o UpdateAllOpts) (UpdateAllResult, error) {
	var res UpdateAllResult
	names := o.namesInRun(o.Registry.Names())
	if len(names) == 0 {
		return res, nil
	}
	// Finished series are never probed; if nothing is active, report
	// them and stop before touching the network.
	if len(o.namesInRun(o.Registry.ActiveNames())) == 0 {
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

	g := &groupRun{o: &o, res: &res, adapters: map[string]adapterResult{}}
	if err := g.prepare(ctx); err != nil {
		return res, err
	}

	for _, name := range names {
		e, _ := o.Registry.Get(name)
		out := MangaOutcome{Name: name}
		if e.Finished {
			out.Status = "finished"
			res.Outcomes = append(res.Outcomes, out)
			continue
		}
		if g.stopped(e) {
			out.Status = "stopped"
			res.Outcomes = append(res.Outcomes, out)
			continue
		}
		adapter, err := g.adapterFor(name, e)
		if err != nil {
			out.Status, out.Err = "failed", err
			o.logf("%s: %s: %v", name, out.Status, err)
			res.Outcomes = append(res.Outcomes, out)
			continue
		}
		r, err := runner(ctx, Opts{
			Mode:        Resume,
			MangaURL:    e.URL,
			Root:        o.Root,
			Name:        name,
			Concurrency: o.Concurrency,
			Site:        adapter.Site,
			Fetcher:     o.Fetcher,
			Logger:      o.Logger,
			NoComments:  adapter.NoComments,
			Preflight:   adapter.Preflight,
			Forbidden:   adapter.Forbidden,
		})
		out.NewChapters = r.NewChapters
		out.MissingImages = r.MissingImages
		out.Empty = r.Empty
		switch {
		case err == nil:
			out.Status = "ok"
			o.Registry.Touch(name, now())
		case errors.Is(err, pageformat.ErrEncoderMissing):
			// Every later manga, of every kind, would fail the same way.
			out.Status, out.Err = "failed", err
			res.Outcomes = append(res.Outcomes, out)
			if serr := o.Registry.Save(); serr != nil {
				o.logf("save registry after abort: %v", serr)
			}
			return res, err
		case stopsGroup(adapter, err):
			out.Status, out.Err = "failed", err
			g.stopAfterRun(e, err)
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

// stopsGroup reports whether err, from an entry run with adapter, would
// fail the rest of its group too: a 403 on a kind that uses the cookie
// (that host's token), or missing extra tools (every entry of the kind).
// A missing encoder is not here: it ends the whole run.
func stopsGroup(adapter siteresolve.Adapter, err error) bool {
	if errors.Is(err, pdfpages.ErrToolsMissing) {
		return true
	}
	return errors.Is(err, fetcher.ErrCloudflareExpired) && usesCookie(adapter)
}

// usesCookie reports whether adapter's pages need a cf_clearance token:
// every kind whose 403 is not always a refusal.
func usesCookie(adapter siteresolve.Adapter) bool {
	return adapter.Forbidden != siteresolve.ForbiddenRefusal
}

// namesInRun keeps the names whose entry is of a kind in o.Kinds.
func (o *UpdateAllOpts) namesInRun(names []string) []string {
	if len(o.Kinds) == 0 {
		return names
	}
	var out []string
	for _, n := range names {
		e, _ := o.Registry.Get(n)
		for _, k := range o.Kinds {
			if kindOf(e) == normKind(k) {
				out = append(out, n)
				break
			}
		}
	}
	return out
}
