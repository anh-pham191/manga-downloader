package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPackPages_Usage(t *testing.T) {
	for name, args := range map[string][]string{
		"no name":         {"--pages", t.TempDir()},
		"no pages":        {"--name", "Sample Manga"},
		"name with slash": {"--name", "a/b", "--pages", t.TempDir()},
		"extra argument":  {"--name", "Sample Manga", "--pages", t.TempDir(), "extra"},
	} {
		t.Run(name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := runPackPages(args, &out, &errOut); code != 2 {
				t.Fatalf("exit %d, want 2; stderr %q", code, errOut.String())
			}
		})
	}
}

func TestRunPackPages_ReportsAndExitsOneOnFailure(t *testing.T) {
	pages, root := t.TempDir(), t.TempDir()
	// A chapter folder with no pages fails before any encoding.
	if err := os.MkdirAll(filepath.Join(pages, "chap-0001"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := runPackPages([]string{"--name", "Sample Manga", "--pages", pages, "--out", root}, &out, &errOut)
	if code != 1 {
		t.Fatalf("exit %d, want 1; stderr %q", code, errOut.String())
	}
	if want := "packed 0: []\nfailed 1: [chap-0001]\n"; out.String() != want {
		t.Errorf("stdout %q, want %q", out.String(), want)
	}
	if !strings.Contains(errOut.String(), "chap-0001: chap-0001 holds no pages") {
		t.Errorf("stderr %q does not give the reason", errOut.String())
	}
	if _, err := os.Stat(filepath.Join(root, "Sample Manga.cbz")); !os.IsNotExist(err) {
		t.Errorf("archive created: %v", err)
	}
}

func TestRunPackPages_NothingToDoExitsZero(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runPackPages([]string{"--name", "Sample Manga", "--pages", t.TempDir(), "--out", t.TempDir()}, &out, &errOut)
	if code != 0 || out.String() != "packed 0: []\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
}
