package comments

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/anhpham/downloader/internal/layout"
)

func TestWritePage_WritesLegacyNamedPNG(t *testing.T) {
	dir := t.TempDir()
	if err := WritePage(dir, []Comment{{Name: "Reader", Body: "Hay quá"}}); err != nil {
		t.Fatalf("WritePage: %v", err)
	}
	f, err := os.Open(filepath.Join(dir, layout.LegacyCommentsFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := png.Decode(f); err != nil {
		t.Fatalf("comments page is not a PNG: %v", err)
	}
}

func TestWritePage_NoCommentsWritesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := WritePage(dir, nil); err != nil {
		t.Fatalf("WritePage: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("dir holds %d files, want none", len(ents))
	}
}
