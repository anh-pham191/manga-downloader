package pdfpages

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveToolUsesFallbackDirs(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // nothing on PATH
	dir := t.TempDir()
	exe := filepath.Join(dir, "pdfimages")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A non-executable file in an earlier dir is skipped.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "pdfimages"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveTool("pdfimages", []string{other, dir})
	if err != nil {
		t.Fatal(err)
	}
	if got != exe {
		t.Fatalf("got %q, want %q", got, exe)
	}
}

func TestResolveToolMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := resolveTool("pdftoppm", []string{t.TempDir()})
	if !errors.Is(err, ErrToolsMissing) {
		t.Fatalf("err = %v, want ErrToolsMissing", err)
	}
}

func TestResolveToolPrefersPath(t *testing.T) {
	onPath := t.TempDir()
	exe := filepath.Join(onPath, "pdfinfo")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fallback := t.TempDir()
	if err := os.WriteFile(filepath.Join(fallback, "pdfinfo"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", onPath)
	got, err := resolveTool("pdfinfo", []string{fallback})
	if err != nil {
		t.Fatal(err)
	}
	if got != exe {
		t.Fatalf("got %q, want %q", got, exe)
	}
}
