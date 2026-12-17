package fetcher

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Two runs at once (say, update-all for two kinds) both write the
// cookie file: one heals the User-Agent while the other sets a token.
// Neither may lose the other's write, and the file must always parse.
func TestCookieFile_ConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	orig := `{"user_agent":"ua-0","cookies":[{"name":"cf_clearance","value":"src","domain":".example.com"},{"name":"other","value":"keep","domain":".example.net"}]}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	const writers = 20
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				errs <- SetClearance(path, fmt.Sprintf("www.site%d.example", i), fmt.Sprintf("tok-%d", i))
			} else {
				errs <- SaveUserAgent(path, fmt.Sprintf("ua-%d", i))
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	cf, err := LoadCookieFile(path)
	if err != nil {
		t.Fatalf("final file does not parse: %v", err)
	}
	got := map[string]string{}
	for _, c := range cf.Cookies {
		got[c.Name+"@"+c.Domain] = c.Value
	}
	want := map[string]string{"cf_clearance@.example.com": "src", "other@.example.net": "keep"}
	for i := 0; i < writers; i += 2 {
		want[fmt.Sprintf("cf_clearance@.site%d.example", i)] = fmt.Sprintf("tok-%d", i)
	}
	if len(got) != len(want) {
		t.Errorf("cookies = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("cookie %s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if cf.UserAgent == "ua-0" {
		t.Errorf("user_agent = %q, want one of the written values", cf.UserAgent)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestSetClearance_MissingFileIsNotCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	if err := SetClearance(path, "sample.example.com", "tok"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cookie file was created: %v", err)
	}
}

func TestDomainOf(t *testing.T) {
	for in, want := range map[string]string{
		"https://sample.example.com/manga/x": "example.com",
		"https://www.example.com/":           "example.com",
		"https://img.example.net:8443/a.jpg": "example.net",
		"https://cdn.example.co.uk/a.jpg":    "example.co.uk",
		"http://127.0.0.1:54321/a":           "127.0.0.1",
		"http://localhost:8080/":             "localhost",
	} {
		if got := DomainOf(in); got != want {
			t.Errorf("DomainOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// A 403 off the page's registrable domain is the other host refusing;
// one on it (any subdomain) stays token expiry.
func TestForbiddenOffHost(t *testing.T) {
	f := ForbiddenOffHost(stubFetcher{err: ErrCloudflareExpired}, "example.com")
	for u, refused := range map[string]bool{
		"https://sample.example.com/chapter/1": false,
		"https://www.example.com/":             false,
		"https://img.example.net/1.jpg":        true,
	} {
		_, err := f.Get(context.Background(), Request{URL: u})
		if errors.Is(err, ErrSiteRefused) != refused || errors.Is(err, ErrCloudflareExpired) == refused {
			t.Errorf("Get(%s) err = %v, want refused=%v", u, err, refused)
		}
		_, err = f.Post(context.Background(), Request{URL: u}, nil)
		if errors.Is(err, ErrSiteRefused) != refused {
			t.Errorf("Post(%s) err = %v, want refused=%v", u, err, refused)
		}
	}
}

// A token stored on a subdomain other than www is the same site's: it
// is replaced, not left beside the new one for the jar to send first.
// Another domain's token, even one ending in the same letters, stays.
func TestSetClearance_SubdomainReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	orig := `{"user_agent":"ua","cookies":[
		{"name":"cf_clearance","value":"stale-sub","domain":"sample.example.com"},
		{"name":"cf_clearance","value":"other","domain":".other.org"},
		{"name":"cf_clearance","value":"stale-img","domain":".img.example.com"},
		{"name":"cf_clearance","value":"lookalike","domain":".notexample.com"}]}`
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetClearance(path, "sample.example.com", "fresh"); err != nil {
		t.Fatal(err)
	}
	cf, err := LoadCookieFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range cf.Cookies {
		got[c.Name+"@"+c.Domain] = c.Value
	}
	want := map[string]string{
		"cf_clearance@.example.com":    "fresh",
		"cf_clearance@.other.org":      "other",
		"cf_clearance@.notexample.com": "lookalike",
	}
	if len(got) != len(want) {
		t.Errorf("cookies = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("cookie %s = %q, want %q (all: %v)", k, got[k], v, got)
		}
	}
	if cf.Cookies[0].Domain != ".example.com" {
		t.Errorf("first cookie = %v, want the matched one updated in place", cf.Cookies[0])
	}

	jar, err := jarFromCookies(cf.Cookies)
	if err != nil {
		t.Fatal(err)
	}
	for host, value := range map[string]string{
		"sample.example.com": "fresh",
		"img.example.com":    "fresh",
		"other.org":          "other",
	} {
		var sent []string
		for _, c := range jar.Cookies(&url.URL{Scheme: "https", Host: host, Path: "/"}) {
			if c.Name == "cf_clearance" {
				sent = append(sent, c.Value)
			}
		}
		if len(sent) != 1 || sent[0] != value {
			t.Errorf("jar sends cf_clearance %v to %s, want only %q", sent, host, value)
		}
	}
}

func TestRegistrableDomain(t *testing.T) {
	for in, want := range map[string]string{
		"sample.example.com":     "example.com",
		"example.com.":           "example.com",
		"example.com:443":        "example.com",
		"example.com.:443":       "example.com",
		"Sample.Example.COM.:80": "example.com",
		"[::1]:8080":             "::1",
	} {
		if got := RegistrableDomain(in); got != want {
			t.Errorf("RegistrableDomain(%q) = %q, want %q", in, got, want)
		}
	}
}
