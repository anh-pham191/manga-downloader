package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// groupKey is the unit update-all heals, probes and stops: one kind of
// site on one host (groupHost). Tokens are per site, and two sites can
// share a kind. host "" in a stop means every host of the kind.
type groupKey struct {
	kind siteresolve.Kind
	host string
}

type adapterResult struct {
	adapter siteresolve.Adapter
	err     error
}

// groupRun is one update-all run's per-group state: the adapter each
// entry resolved to (resolved once), the User-Agent the run settled on,
// and the groups stopped so far.
type groupRun struct {
	o        *UpdateAllOpts
	res      *UpdateAllResult
	adapters map[string]adapterResult
	settled  string
	stops    map[groupKey]bool
}

// prepare heals the User-Agent and probes each cookie group's first
// active entry, in registry order, before any entry runs. A kind that
// uses no cookie (Madara) gets neither, and nor does an entry whose
// adapter cannot be resolved: its run reports that.
func (g *groupRun) prepare(ctx context.Context) error {
	for _, key := range g.groups() {
		name, _ := FirstEntryOfGroup(g.o.Registry, key.kind, key.host)
		e, _ := g.o.Registry.Get(name)
		adapter, err := g.adapterFor(name, e)
		if err != nil || !usesCookie(adapter) {
			continue
		}
		if !g.heal(ctx, key, e) {
			continue
		}
		if err := g.probe(ctx, key, name, e, adapter); err != nil {
			return err
		}
	}
	return nil
}

// groups lists the (kind, host) groups of the run's active entries, in
// the order of each group's first entry.
func (g *groupRun) groups() []groupKey {
	seen := map[groupKey]bool{}
	var out []groupKey
	for _, n := range g.o.namesInRun(g.o.Registry.ActiveNames()) {
		e, _ := g.o.Registry.Get(n)
		k := keyOf(e)
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// heal repairs the User-Agent against e, the group's first entry, and
// reports whether the group may go on to its probe. The cookie file
// keeps one User-Agent, so the first group to verify one settles it for
// the run; a later group whose token needs another stops instead of
// breaking the groups before it.
func (g *groupRun) heal(ctx context.Context, key groupKey, e registry.Entry) bool {
	h := g.o.Healer
	if h == nil {
		return true
	}
	before := h.UserAgent()
	ua, changed, err := h.HealUserAgent(ctx, e.URL)
	switch {
	case err == nil:
	case errors.Is(err, fetcher.ErrCloudflareExpired):
		g.stop(key, err, "")
		return false
	case fetcher.Classify(err) == fetcher.KindHostUnreachable:
		// The probe decides whether the host moved.
		return true
	default:
		g.o.logf("user-agent check on %s: %v", key.host, err)
		g.stop(key, err, "")
		return false
	}
	if !changed {
		if g.settled == "" {
			g.settled = ua
		}
		return true
	}
	if g.settled != "" && ua != g.settled {
		h.SetUserAgent(before)
		g.stop(key, ErrUserAgentConflict, "")
		return false
	}
	g.settled = ua
	g.o.logf("user-agent healed on %s", key.host)
	if g.o.OnUserAgentHealed != nil {
		g.o.OnUserAgentHealed(ua)
	}
	return true
}

// probe lists the chapters of e, the group's first entry, through the
// raw fetcher, separating a Cloudflare 403 (that host's token: stop the
// group) from an unreachable host (ask for its new domain).
func (g *groupRun) probe(ctx context.Context, key groupKey, name string, e registry.Entry, adapter siteresolve.Adapter) error {
	_, err := adapter.Site.ListChapters(ctx, e.URL)
	if err == nil {
		return nil
	}
	switch fetcher.Classify(err) {
	case fetcher.KindCloudflare:
		g.stop(key, err, "")
	case fetcher.KindHostUnreachable:
		return g.moveDomain(ctx, key, e, adapter, err)
	default:
		// Only an unreachable host can prompt for a domain, so probing
		// more entries would add nothing the main loop does not already
		// do for each one; it records this entry's failure.
		g.o.logf("preflight: %s: %v", name, err)
	}
	return nil
}

// moveDomain asks for the new host of an unreachable group and, once
// the new host answers, rewrites the entries of that kind on that host
// only. A new host that answers 403 needs its own token first, so the
// registry is left alone and the group stops naming it.
func (g *groupRun) moveDomain(ctx context.Context, key groupKey, e registry.Entry, adapter siteresolve.Adapter, cause error) error {
	g.o.logf("preflight: %s unreachable: %v", key.host, cause)
	newHost := ""
	if g.o.AskDomain != nil {
		newHost = g.o.AskDomain(key.kind, key.host, cause)
	}
	if newHost == "" {
		g.stop(key, fmt.Errorf("%w: %v", ErrDomainMoved, cause), "")
		return nil
	}
	candidate, err := registry.SwapHost(e.URL, newHost)
	if err != nil {
		g.stop(key, fmt.Errorf("%w: %v", ErrDomainMoved, err), "")
		return nil
	}
	if _, verr := adapter.Site.ListChapters(ctx, candidate); verr != nil {
		if fetcher.Classify(verr) == fetcher.KindCloudflare {
			g.stop(key, verr, hostOf(candidate))
			return nil
		}
		g.stop(key, fmt.Errorf("%w: new host %s also failed: %v", ErrDomainMoved, newHost, verr), "")
		return nil
	}
	inGroup := func(x registry.Entry) bool { return keyOf(x) == key }
	if _, err := g.o.Registry.RewriteHostWhere(newHost, inGroup); err != nil {
		return err
	}
	if err := g.o.Registry.Save(); err != nil {
		return fmt.Errorf("save registry after host rewrite: %w", err)
	}
	to := hostOf(candidate)
	g.res.Moved = append(g.res.Moved, MovedHost{Kind: key.kind, From: key.host, To: to})
	g.o.logf("%s entries on %s rewritten to %s", key.kind, key.host, to)
	return nil
}

// stop records key as stopped, with its cause.
func (g *groupRun) stop(key groupKey, cause error, newHost string) {
	if g.stops == nil {
		g.stops = map[groupKey]bool{}
	}
	g.stops[key] = true
	g.res.Stopped = append(g.res.Stopped, StoppedGroup{Kind: key.kind, Host: key.host, Cause: cause, NewHost: newHost})
	g.o.logf("stopped %s on %s: %v", key.kind, key.host, cause)
}

// stopAfterRun stops the group of e after its run failed with err
// (stopsGroup). Missing tools stop every host of the kind.
func (g *groupRun) stopAfterRun(e registry.Entry, err error) {
	key := keyOf(e)
	if errors.Is(err, pdfpages.ErrToolsMissing) {
		key.host = ""
	}
	g.stop(key, err, "")
}

// stopped reports whether e's group, or its whole kind, has stopped.
func (g *groupRun) stopped(e registry.Entry) bool {
	key := keyOf(e)
	return g.stops[key] || g.stops[groupKey{kind: key.kind}]
}

// adapterFor gives the adapter an entry runs with: o.Resolve's, or by
// default siteresolve's adapter for the entry's kind. Each entry is
// resolved once per run.
func (g *groupRun) adapterFor(name string, e registry.Entry) (siteresolve.Adapter, error) {
	if r, ok := g.adapters[name]; ok {
		return r.adapter, r.err
	}
	var r adapterResult
	if g.o.Resolve != nil {
		r.adapter, r.err = g.o.Resolve(e)
	} else {
		r.adapter, r.err = siteresolve.For(siteresolve.Kind(e.Kind), g.o.Fetcher, g.o.Logger)
	}
	g.adapters[name] = r
	return r.adapter, r.err
}

// FirstEntryOfGroup names the first active registry entry of kind on
// host: the entry that group's User-Agent and domain-move probes use.
// ok is false when there is none.
func FirstEntryOfGroup(reg *registry.Registry, kind siteresolve.Kind, host string) (name string, ok bool) {
	want := groupKey{kind: normKind(kind), host: trimWWW(host)}
	for _, n := range reg.ActiveNames() {
		if e, _ := reg.Get(n); keyOf(e) == want {
			return n, true
		}
	}
	return "", false
}

func keyOf(e registry.Entry) groupKey {
	return groupKey{kind: kindOf(e), host: groupHost(e.URL)}
}

// groupHost is the host a group is keyed by. A token covers a site with
// and without "www.", so both spellings are one group: one heal, one
// probe, one domain question, and a move rewrites entries on either.
func groupHost(raw string) string {
	return trimWWW(hostOf(raw))
}

func trimWWW(host string) string {
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}

// kindOf is e's kind, with the empty kind spelled as the source.
func kindOf(e registry.Entry) siteresolve.Kind {
	return normKind(siteresolve.Kind(e.Kind))
}

func normKind(k siteresolve.Kind) siteresolve.Kind {
	if siteresolve.IsSource(k) {
		return siteresolve.KindSource
	}
	return k
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}
