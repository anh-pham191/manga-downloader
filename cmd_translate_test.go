package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/pageformat"
)

func TestRunTranslate_RequiresNameAndPages(t *testing.T) {
	for _, args := range [][]string{nil, {"--name", "Sample Manga"}, {"--pages", t.TempDir()}} {
		var out, errb bytes.Buffer
		if code := runTranslateTo(args, &out, &errb); code != 2 {
			t.Errorf("args %v: exit %d, want 2", args, code)
		}
		if !strings.Contains(errb.String(), "usage: downloader translate") {
			t.Errorf("args %v: stderr = %q, want usage", args, errb.String())
		}
	}
}

func TestRunTranslate_MissingStyleSaysWhere(t *testing.T) {
	work := t.TempDir()
	var out, errb bytes.Buffer
	code := runTranslateTo([]string{"--name", "Sample Manga", "--pages", t.TempDir(), "--work", work}, &out, &errb)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if want := filepath.Join(work, "style.md"); !strings.Contains(errb.String(), want) {
		t.Errorf("stderr = %q, want it to name %s", errb.String(), want)
	}
}

func TestRunTranslatePack_ReportsSkipped(t *testing.T) {
	root, work := t.TempDir(), t.TempDir()
	chap := filepath.Join(work, "chap-0033")
	if err := os.MkdirAll(filepath.Join(chap, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chap, "READY"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chap, "out", "001.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An archive that already holds chapter 33.
	f, err := os.Create(filepath.Join(root, "Sample Manga.cbz"))
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "chap-0033/001.avif", Method: zip.Store})
	w.Write([]byte("existing")) //nolint:errcheck
	zw.Close()                  //nolint:errcheck
	f.Close()                   //nolint:errcheck

	var out, errb bytes.Buffer
	code := runTranslatePackTo([]string{"--name", "Sample Manga", "--out", root, "--work", work}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "skipped 1: [chap-0033]") {
		t.Errorf("stdout = %q, want chap-0033 listed as skipped", out.String())
	}
}

func TestRunTranslatePack_UnreadablePageFails(t *testing.T) {
	if err := pageformat.CheckEncoder(); err != nil {
		t.Skip("avifenc not installed")
	}
	root, work := t.TempDir(), t.TempDir()
	chap := filepath.Join(work, "chap-0034")
	if err := os.MkdirAll(filepath.Join(chap, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chap, "READY"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chap, "out", "001.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errb bytes.Buffer
	code := runTranslatePackTo([]string{"--name", "Sample Manga", "--out", root, "--work", work}, &out, &errb)
	if code != 1 {
		t.Fatalf("exit %d, want 1; stdout %q stderr %q", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), "not packed (unreadable pages) 1: [chap-0034]") {
		t.Errorf("stdout = %q, want chap-0034 listed as not packed", out.String())
	}
}
