package translate

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/anhpham/downloader/internal/pageformat"
)

// skipPackWithoutAVIF skips pack tests on machines without avifenc.
func skipPackWithoutAVIF(t *testing.T) {
	t.Helper()
	if err := pageformat.CheckEncoder(); err != nil {
		t.Skip("avifenc not installed")
	}
}

func packPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 15), uint8(y * 10), 90, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// packChapter makes a work chapter folder with the given lettered pages
// in out/ and, when marker is not empty, that marker file.
func packChapter(t *testing.T, work, name, marker string, pages ...string) {
	t.Helper()
	out := filepath.Join(work, name, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if err := os.WriteFile(filepath.Join(out, p), packPNG(t), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if marker != "" {
		if err := os.WriteFile(filepath.Join(work, name, marker), []byte("reason\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// packEntries maps every entry name in the archive to its bytes.
func packEntries(t *testing.T, cbz string) map[string][]byte {
	t.Helper()
	zr, err := zip.OpenReader(cbz)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = b
	}
	return out
}

func entryNames(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func packZip(t *testing.T, cbz string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(cbz)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, n := range entryNames(entries) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entries[n]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func packIsAVIF(b []byte) bool { return pageformat.Sniff(b) == pageformat.AVIF }

func assertPackList(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestPack_AddsReadyChapters(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packZip(t, cbz, map[string][]byte{"chap-0001/001.jpg": []byte("old page")})
	packChapter(t, work, "chap-0035", "READY", "p2.png", "p1.png", ".DS_Store")
	packChapter(t, work, "chap-0034", "READY", "001.png", "002.png", "003.png")

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0034", "chap-0035"})
	assertPackList(t, "Skipped", res.Skipped, nil)
	assertPackList(t, "NotReady", res.NotReady, nil)

	got := packEntries(t, cbz)
	want := []string{
		"chap-0001/001.jpg",
		"chap-0034/001.avif", "chap-0034/002.avif", "chap-0034/003.avif",
		"chap-0035/001.avif", "chap-0035/002.avif",
	}
	assertPackList(t, "entries", entryNames(got), want)
	for _, n := range want[1:] {
		if !packIsAVIF(got[n]) {
			t.Errorf("%s is not AVIF", n)
		}
	}
	if string(got["chap-0001/001.jpg"]) != "old page" {
		t.Error("existing entry changed")
	}
	for _, ch := range []string{"chap-0034", "chap-0035"} {
		if _, err := os.Stat(filepath.Join(work, ch, "PACKED")); err != nil {
			t.Errorf("%s has no PACKED marker: %v", ch, err)
		}
	}
}

func TestPack_SkipsChapterAlreadyInArchive(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	before := map[string][]byte{
		"chap-0033/001.avif": []byte("first page bytes"),
		"chap-0033/002.avif": []byte("second page bytes"),
	}
	packZip(t, cbz, before)
	packChapter(t, work, "chap-0033", "READY", "001.png", "002.png", "003.png")
	packChapter(t, work, "chap-0034", "READY", "001.png")

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0034"})
	assertPackList(t, "Skipped", res.Skipped, []string{"chap-0033"})

	got := packEntries(t, cbz)
	for n, b := range before {
		if !bytes.Equal(got[n], b) {
			t.Errorf("%s changed", n)
		}
	}
	assertPackList(t, "entries", entryNames(got), []string{
		"chap-0033/001.avif", "chap-0033/002.avif", "chap-0034/001.avif",
	})
	if _, err := os.Stat(filepath.Join(work, "chap-0033", "PACKED")); err == nil {
		t.Error("skipped chapter was marked PACKED")
	}
}

func TestPack_HeldAndUnfinishedAreNotReady(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-0036", "HELD", "001.png")
	packChapter(t, work, "chap-0037", "", "001.png")
	if err := os.MkdirAll(filepath.Join(work, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, nil)
	assertPackList(t, "NotReady", res.NotReady, []string{"chap-0036", "chap-0037"})
	if _, err := os.Stat(cbz); !os.IsNotExist(err) {
		t.Errorf("archive was written with nothing to pack: %v", err)
	}
}

func TestPack_CreatesArchiveWhenMissing(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-0227-5", "READY", "001.png", "002.png")

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0227-5"})
	assertPackList(t, "entries", entryNames(packEntries(t, cbz)), []string{
		"chap-0227-5/001.avif", "chap-0227-5/002.avif",
	})
}

func TestPack_SecondPackPacksNothing(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-0034", "READY", "001.png")

	if _, err := Pack(context.Background(), work, cbz, 0, 0); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(cbz)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, nil)
	assertPackList(t, "Skipped", res.Skipped, nil)
	assertPackList(t, "NotReady", res.NotReady, nil)
	second, err := os.ReadFile(cbz)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Error("second pack rewrote the archive")
	}
}

func TestPack_RangeFilters(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	for _, ch := range []string{"chap-0009", "chap-0010", "chap-0010-5", "chap-0011", "chap-0012"} {
		packChapter(t, work, ch, "READY", "001.png")
	}

	res, err := Pack(context.Background(), work, cbz, 10, 11)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0010", "chap-0010-5", "chap-0011"})

	res, err = Pack(context.Background(), work, cbz, 12, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0012"})

	res, err = Pack(context.Background(), work, cbz, 0, 9)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0009"})
}

func TestPack_FollowsArchiveWidth(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packZip(t, cbz, map[string][]byte{"chap-033/001.avif": []byte("kept")})
	packChapter(t, work, "chap-0033", "READY", "001.png")
	packChapter(t, work, "chap-0034", "READY", "001.png")

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Skipped", res.Skipped, []string{"chap-0033"})
	assertPackList(t, "Packed", res.Packed, []string{"chap-0034"})
	assertPackList(t, "entries", entryNames(packEntries(t, cbz)), []string{
		"chap-033/001.avif", "chap-034/001.avif",
	})
}

func TestPack_UnreadablePageIsNotPacked(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-0034", "READY", "001.png")
	packChapter(t, work, "chap-0035", "READY", "001.png", "002.png")
	if err := os.WriteFile(filepath.Join(work, "chap-0035", "out", "002.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-0034"})
	assertPackList(t, "Failed", res.Failed, []string{"chap-0035"})
	assertPackList(t, "entries", entryNames(packEntries(t, cbz)), []string{"chap-0034/001.avif"})
	if _, err := os.Stat(filepath.Join(work, "chap-0035", "PACKED")); err == nil {
		t.Error("chapter with an unreadable page was marked PACKED")
	}
}

func TestPack_OnlyUnreadableChapterLeavesArchiveAlone(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-0035", "READY", "001.png")
	if err := os.WriteFile(filepath.Join(work, "chap-0035", "out", "001.png"), []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, nil)
	assertPackList(t, "Failed", res.Failed, []string{"chap-0035"})
	if _, err := os.Stat(cbz); !os.IsNotExist(err) {
		t.Errorf("archive was written with nothing packed: %v", err)
	}
}

func TestPack_NewArchiveUsesFourDigits(t *testing.T) {
	skipPackWithoutAVIF(t)
	work := t.TempDir()
	cbz := filepath.Join(t.TempDir(), "Sample Manga.cbz")
	packChapter(t, work, "chap-34", "READY", "001.png")

	res, err := Pack(context.Background(), work, cbz, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertPackList(t, "Packed", res.Packed, []string{"chap-34"})
	assertPackList(t, "entries", entryNames(packEntries(t, cbz)), []string{"chap-0034/001.avif"})
}
