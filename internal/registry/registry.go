// Package registry persists the source URL of every archived manga so
// update-all can find new chapters without the operator re-pasting
// URLs. One JSON file per manga root.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

const FileName = ".registry.json"

type Entry struct {
	URL        string    `json:"url"`
	Added      time.Time `json:"added"`
	LastSynced time.Time `json:"last_synced,omitzero"`
	// Finished marks a completed series: update-all skips it entirely.
	Finished bool `json:"finished,omitempty"`
	// Kind names the kind of site the URL is on (see internal/siteresolve).
	// Empty is the original source site, so older entries need no migration.
	Kind string `json:"kind,omitempty"`
}

type Registry struct {
	Version int              `json:"version"`
	Manga   map[string]Entry `json:"manga"`
	root    string
	// changes replays this process's edits onto the file as Save finds
	// it, so a long run (update-all) cannot drop what another process
	// wrote after this one loaded.
	changes []func(map[string]Entry)
}

// Load reads <root>/.registry.json. A missing file yields an empty
// registry; a malformed one is an error so we never silently wipe it.
func Load(root string) (*Registry, error) {
	r, err := read(root)
	if err != nil {
		return nil, err
	}
	r.root = root
	return r, nil
}

func read(root string) (*Registry, error) {
	r := &Registry{Version: 1, Manga: map[string]Entry{}}
	b, err := os.ReadFile(filepath.Join(root, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("registry %s is corrupt: %w", FileName, err)
	}
	if r.Manga == nil {
		r.Manga = map[string]Entry{}
	}
	if r.Version == 0 {
		r.Version = 1
	}
	return r, nil
}

// Save writes atomically (tmp + rename) under a file lock so two
// concurrent downloader processes cannot interleave writes. Under the
// lock it re-reads the file and replays only this registry's own
// changes onto it, then adopts the merged result.
func (r *Registry) Save() error {
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		return err
	}
	lockPath := filepath.Join(r.root, FileName+".lock")
	lock := flock.New(lockPath)
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock()

	disk, err := read(r.root)
	if err != nil {
		return err
	}
	for _, change := range r.changes {
		change(disk.Manga)
	}
	merged := &Registry{Version: r.Version, Manga: disk.Manga}
	b, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	final := filepath.Join(r.root, FileName)
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	r.Manga = merged.Manga
	r.changes = nil
	return nil
}

// apply runs change on the in-memory registry now and records it for
// Save to replay onto the file.
func (r *Registry) apply(change func(map[string]Entry)) {
	change(r.Manga)
	r.changes = append(r.changes, change)
}

// Upsert sets the URL, creating the entry if needed. Every other field
// (kind, finished, last synced) is kept.
func (r *Registry) Upsert(name, rawURL string) {
	added := time.Now()
	r.apply(func(m map[string]Entry) {
		e, ok := m[name]
		if !ok {
			e.Added = added
		}
		e.URL = rawURL
		m[name] = e
	})
}

func (r *Registry) Touch(name string, at time.Time) {
	r.apply(func(m map[string]Entry) {
		if e, ok := m[name]; ok {
			e.LastSynced = at
			m[name] = e
		}
	})
}

// SetFinished sets or clears the finished flag. Returns false if the
// name is not registered (nothing is created).
func (r *Registry) SetFinished(name string, finished bool) bool {
	if _, ok := r.Manga[name]; !ok {
		return false
	}
	r.apply(func(m map[string]Entry) {
		if e, ok := m[name]; ok {
			e.Finished = finished
			m[name] = e
		}
	})
	return true
}

// SetKind records the kind of site an entry is on. Returns false if the
// name is not registered (nothing is created).
func (r *Registry) SetKind(name, kind string) bool {
	if _, ok := r.Manga[name]; !ok {
		return false
	}
	r.apply(func(m map[string]Entry) {
		if e, ok := m[name]; ok {
			e.Kind = kind
			m[name] = e
		}
	})
	return true
}

// ActiveNames is Names() minus finished entries.
func (r *Registry) ActiveNames() []string {
	var out []string
	for _, n := range r.Names() {
		if !r.Manga[n].Finished {
			out = append(out, n)
		}
	}
	return out
}

func (r *Registry) Get(name string) (Entry, bool) {
	e, ok := r.Manga[name]
	return e, ok
}

func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.Manga))
	for k := range r.Manga {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// parseHost normalises newHost ("example.com" or "http://example.com",
// https assumed when no scheme is given) into a *url.URL carrying only
// a valid scheme+host, or an error if it can't be parsed as one.
func parseHost(newHost string) (*url.URL, error) {
	newHost = strings.TrimSpace(newHost)
	if !strings.Contains(newHost, "://") {
		newHost = "https://" + newHost
	}
	nu, err := url.Parse(newHost)
	if err != nil || nu.Host == "" {
		return nil, fmt.Errorf("invalid host %q", newHost)
	}
	return nu, nil
}

// SwapHost replaces rawURL's scheme+host with newHost's, keeping the
// path and query untouched. newHost may be "example.com" (https
// assumed) or "http://example.com".
func SwapHost(rawURL, newHost string) (string, error) {
	nu, err := parseHost(newHost)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	u.Scheme = nu.Scheme
	u.Host = nu.Host
	return u.String(), nil
}

// RewriteHostWhere swaps the scheme+host of every stored URL whose
// entry match accepts, keeping path and query. newHost may be
// "example.com" (https assumed) or "http://example.com". newHost is
// validated up front (even for an empty registry), and the rewrite is
// all-or-nothing: on any malformed URL among the matched entries, the
// registry is left completely untouched and the error is returned.
func (r *Registry) RewriteHostWhere(newHost string, match func(Entry) bool) (int, error) {
	nu, err := parseHost(newHost)
	if err != nil {
		return 0, err
	}
	rewritten := make(map[string]string, len(r.Manga))
	for name, e := range r.Manga {
		if !match(e) {
			continue
		}
		u, err := url.Parse(e.URL)
		if err != nil {
			return 0, err
		}
		u.Scheme = nu.Scheme
		u.Host = nu.Host
		rewritten[name] = u.String()
	}
	r.apply(func(m map[string]Entry) {
		for name, newURL := range rewritten {
			if e, ok := m[name]; ok {
				e.URL = newURL
				m[name] = e
			}
		}
	})
	return len(rewritten), nil
}

// Root returns the manga root this registry was loaded from.
func (r *Registry) Root() string {
	return r.root
}
