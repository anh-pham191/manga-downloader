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

func TestWritePageComments_NamedAfterThePage(t *testing.T) {
	dir := t.TempDir()
	if err := WritePageComments(dir, 3, []Comment{{Name: "Reader", Body: "Hay quá"}}); err != nil {
		t.Fatalf("WritePageComments: %v", err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != layout.PageCommentsName(3, "png") {
		t.Fatalf("dir holds %v, want only %s", ents, layout.PageCommentsName(3, "png"))
	}
	if err := WritePageComments(dir, 4, nil); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("no comments still wrote a page: %v", ents)
	}
}

func TestPageCommentsTitle(t *testing.T) {
	if got := PageCommentsTitle(3, 2); got != "Bình Luận trang 3 (2)" {
		t.Fatalf("PageCommentsTitle = %q", got)
	}
}
