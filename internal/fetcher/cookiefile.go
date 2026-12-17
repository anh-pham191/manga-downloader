package fetcher

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofrs/flock"
)

// SetClearance sets the cf_clearance cookie for host's registrable
// domain to value, on "."+domain so every subdomain sends it. An
// existing cf_clearance is the same site's when its domain, once a
// leading "." and "www." are ignored, is the registrable domain or a
// subdomain of it; the first is updated in place, and any further one
// (a stale copy the jar would also send) is dropped. A cf_clearance on
// any other domain is kept. Every other cookie, the
// user_agent and any other field are kept. A missing file is an error:
// a file without a User-Agent would only produce 403s.
func SetClearance(path, host, value string) error {
	domain := RegistrableDomain(host)
	stored := domain
	if net.ParseIP(domain) == nil && strings.Contains(domain, ".") {
		stored = "." + domain
	}
	return updateCookieFile(path, func(raw map[string]json.RawMessage) error {
		var cookies []json.RawMessage
		if c, ok := raw["cookies"]; ok {
			if err := json.Unmarshal(c, &cookies); err != nil {
				return fmt.Errorf("cookies: %w", err)
			}
		}
		out := make([]json.RawMessage, 0, len(cookies)+1)
		set := false
		for _, c := range cookies {
			var rec CookieRecord
			if err := json.Unmarshal(c, &rec); err != nil {
				return fmt.Errorf("cookie: %w", err)
			}
			if rec.Name == "cf_clearance" && sameSite(rec.Domain, domain) {
				if set {
					continue
				}
				updated, err := withFields(c, map[string]string{"value": value, "domain": stored})
				if err != nil {
					return err
				}
				c, set = updated, true
			}
			out = append(out, c)
		}
		if !set {
			added, err := json.Marshal(CookieRecord{Name: "cf_clearance", Value: value, Domain: stored})
			if err != nil {
				return err
			}
			out = append(out, added)
		}
		enc, err := json.Marshal(out)
		if err != nil {
			return err
		}
		raw["cookies"] = enc
		return nil
	})
}

// sameSite reports whether a cookie on cookieDomain belongs to the
// registrable domain: ".example.com", "www.example.com" and
// "sample.example.com" do for "example.com"; "notexample.com" does not.
func sameSite(cookieDomain, domain string) bool {
	key := strings.TrimPrefix(strings.ToLower(strings.TrimPrefix(cookieDomain, ".")), "www.")
	domain = strings.ToLower(domain)
	return key == domain || strings.HasSuffix(key, "."+domain)
}

// withFields returns the JSON object obj with each of set's fields
// replaced, keeping its other fields.
func withFields(obj json.RawMessage, set map[string]string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(obj, &fields); err != nil {
		return nil, fmt.Errorf("cookie: %w", err)
	}
	for k, v := range set {
		enc, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		fields[k] = enc
	}
	return json.Marshal(fields)
}

// updateCookieFile applies change to the cookie file's top-level object.
// Two runs may write the file at once (a User-Agent heal and a new
// token), so it holds an exclusive lock on path+".lock", re-reads the
// file under it, and replaces the file by renaming a temporary file in
// the same folder: a reader never sees half a file, and no writer
// overwrites another's change with what it read earlier.
func updateCookieFile(path string, change func(raw map[string]json.RawMessage) error) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	lock := flock.New(path + ".lock")
	if err := lock.Lock(); err != nil {
		return fmt.Errorf("lock %s: %w", path, err)
	}
	defer lock.Unlock() //nolint:errcheck // closing the lock file releases it anyway

	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if raw == nil {
		return fmt.Errorf("parse %s: not a JSON object", path)
	}
	if err := change(raw); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return replaceFile(path, append(out, '\n'))
}

// replaceFile writes b to a new private file beside path, flushes it to
// disk, and renames it over path.
func replaceFile(path string, b []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
