package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/registry"
)

const secretToken = "tok-NEW-secret"

func writeCookies(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cookies.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// rawCookies reads the file back as written, keeping every field.
func rawCookies(t *testing.T, path string) (string, []map[string]string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		UserAgent string              `json:"user_agent"`
		Cookies   []map[string]string `json:"cookies"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("parse %s: %v\n%s", path, err, b)
	}
	return f.UserAgent, f.Cookies
}

// setToken runs the command and returns its exit code and all output.
func setToken(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var code int
	var stdout string
	stderr := captureStderr(t, func() {
		stdout = captureStdout(t, func() { code = runSetToken(args) })
	})
	return code, stdout + stderr
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = orig }()
	fn()
	w.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestSetToken_OnlyTouchesItsDomain(t *testing.T) {
	path := writeCookies(t, `{"user_agent":"UA exactly as pasted","extra":{"k":1},"cookies":[
		{"name":"cf_clearance","value":"source-tok","domain":".example.org"},
		{"name":"cf_clearance","value":"old","domain":".example.com","path":"/"},
		{"name":"session","value":"s1","domain":".example.com"},
		{"name":"cf_clearance","value":"cdn","domain":".example.net"}]}`)
	code, out := setToken(t, "--cookies", path, "sample.example.com", secretToken)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if strings.Contains(out, secretToken) {
		t.Errorf("output prints the token: %q", out)
	}
	ua, cookies := rawCookies(t, path)
	if ua != "UA exactly as pasted" {
		t.Errorf("user_agent = %q", ua)
	}
	want := []map[string]string{
		{"name": "cf_clearance", "value": "source-tok", "domain": ".example.org"},
		{"name": "cf_clearance", "value": secretToken, "domain": ".example.com", "path": "/"},
		{"name": "session", "value": "s1", "domain": ".example.com"},
		{"name": "cf_clearance", "value": "cdn", "domain": ".example.net"},
	}
	if len(cookies) != len(want) {
		t.Fatalf("cookies = %v, want %v", cookies, want)
	}
	for i := range want {
		for k, v := range want[i] {
			if cookies[i][k] != v {
				t.Errorf("cookie %d %s = %q, want %q (%v)", i, k, cookies[i][k], v, cookies[i])
			}
		}
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"extra"`) {
		t.Errorf("unknown top-level field dropped:\n%s", b)
	}
}

func TestSetToken_DotAndWwwMatch(t *testing.T) {
	for _, c := range []struct{ stored, host string }{
		{"www.example.com", "example.com"},
		{"example.com", "www.example.com"},
		{".www.example.com", "sample.example.com"},
	} {
		path := writeCookies(t, `{"user_agent":"ua","cookies":[{"name":"cf_clearance","value":"old","domain":"`+c.stored+`"}]}`)
		if code, out := setToken(t, "--cookies", path, c.host, secretToken); code != 0 {
			t.Fatalf("%v: exit %d: %s", c, code, out)
		}
		_, cookies := rawCookies(t, path)
		if len(cookies) != 1 || cookies[0]["value"] != secretToken || cookies[0]["domain"] != ".example.com" {
			t.Errorf("%v: cookies = %v, want one cf_clearance on .example.com with the new value", c, cookies)
		}
	}
	// A domain with no cf_clearance yet gets one added.
	path := writeCookies(t, `{"user_agent":"ua","cookies":[{"name":"cf_clearance","value":"src","domain":".example.org"}]}`)
	if code, out := setToken(t, "--cookies", path, "sample.example.com", secretToken); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	_, cookies := rawCookies(t, path)
	if len(cookies) != 2 || cookies[0]["value"] != "src" || cookies[1]["domain"] != ".example.com" || cookies[1]["value"] != secretToken {
		t.Errorf("cookies = %v, want the source cookie kept and one added for .example.com", cookies)
	}
}

func TestSetToken_KindNeedsOneHost(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert("a", "https://sample.example.com/truyen/a")
	reg.SetKind("a", "comicservice")
	reg.Upsert("b", "https://sample.example.com/truyen/b")
	reg.SetKind("b", "comicservice")
	reg.SetFinished("b", true)
	reg.Upsert("src", "https://example.org/truyen-tranh/src")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	cookies := `{"user_agent":"ua","cookies":[{"name":"cf_clearance","value":"old","domain":".example.org"}]}`

	path := writeCookies(t, cookies)
	if code, out := setToken(t, "--out", dir, "--cookies", path, "--kind", "comicservice", secretToken); code != 0 {
		t.Fatalf("one host: exit %d: %s", code, out)
	}
	_, got := rawCookies(t, path)
	if len(got) != 2 || got[1]["domain"] != ".example.com" || got[1]["value"] != secretToken {
		t.Errorf("cookies = %v, want the comicservice host's token added", got)
	}

	// The empty kind is the source.
	path = writeCookies(t, cookies)
	if code, out := setToken(t, "--out", dir, "--cookies", path, "--kind", "", secretToken); code != 0 {
		t.Fatalf("source: exit %d: %s", code, out)
	}
	if _, got = rawCookies(t, path); len(got) != 1 || got[0]["value"] != secretToken {
		t.Errorf("cookies = %v, want the source token replaced", got)
	}

	// No entries of the kind.
	path = writeCookies(t, cookies)
	code, out := setToken(t, "--out", dir, "--cookies", path, "--kind", "madara", secretToken)
	if code == 0 || !strings.Contains(out, "madara") {
		t.Errorf("no entries: exit %d, out %q; want an error naming the kind", code, out)
	}

	// Two hosts: the error lists them and nothing is written.
	reg.Upsert("c", "https://other.example.net/truyen/c")
	reg.SetKind("c", "comicservice")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	path = writeCookies(t, cookies)
	code, out = setToken(t, "--out", dir, "--cookies", path, "--kind", "comicservice", secretToken)
	if code == 0 || !strings.Contains(out, "sample.example.com") || !strings.Contains(out, "other.example.net") {
		t.Errorf("two hosts: exit %d, out %q; want an error listing both", code, out)
	}
	if b, _ := os.ReadFile(path); string(b) != cookies {
		t.Errorf("cookie file changed on error:\n%s", b)
	}
	if strings.Contains(out, secretToken) {
		t.Errorf("output prints the token: %q", out)
	}
}

func TestSetToken_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	code, out := setToken(t, "--cookies", path, "sample.example.com", secretToken)
	if code == 0 || !strings.Contains(out, "No cookie file at "+path) {
		t.Errorf("exit %d, out %q; want the cookie-file instructions", code, out)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cookie file was created: %v", err)
	}
}

// A cf_clearance value can start with "-". Whether or not it is taken
// as a flag, no output may echo it; after "--" it is stored.
func TestSetToken_DashValueNeverPrinted(t *testing.T) {
	dir := t.TempDir()
	reg, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg.Upsert("src", "https://example.org/truyen-tranh/src")
	if err := reg.Save(); err != nil {
		t.Fatal(err)
	}
	const cookies = `{"user_agent":"ua","cookies":[{"name":"cf_clearance","value":"old","domain":".example.org"}]}`
	for _, value := range []string{"-SECRETtok", "--SECRETtok"} {
		for _, target := range [][]string{{"--kind", ""}, {"sample.example.org"}} {
			for _, dashes := range []bool{false, true} {
				path := writeCookies(t, cookies)
				args := append([]string{"--out", dir, "--cookies", path}, target...)
				if dashes {
					args = append(args, "--")
				}
				args = append(args, value)
				code, out := setToken(t, args...)
				if strings.Contains(out, "SECRETtok") {
					t.Errorf("%q: output echoes the token: %q", args, out)
				}
				_, got := rawCookies(t, path)
				stored := code == 0 && len(got) == 1 && got[0]["value"] == value
				if dashes && !stored {
					t.Errorf("%q: exit %d, cookies %v; want the value stored", args, code, got)
				}
				if !stored && code != 2 {
					t.Errorf("%q: exit %d, want 2 when the value is not stored", args, code)
				}
			}
		}
	}
}
