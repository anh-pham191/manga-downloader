package packpages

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

func requireEncoder(t *testing.T) {
	t.Helper()
	if err := pageformat.CheckEncoder(); err != nil {
		t.Skip(err)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 24))
	for x := 0; x < 16; x++ {
		img.Set(x, x, color.Black)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// archiveEntries maps each entry of the archive at p to its bytes and
// checks every entry is stored, not deflated.
func archiveEntries(t *testing.T, p string) map[string][]byte {
	t.Helper()
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out := map[string][]byte{}
	for _, f := range zr.File {
		if f.Method != zip.Store {
			t.Errorf("%s is not stored", f.Name)
		}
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

func names(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func writeArchive(t *testing.T, p string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, n := range names(entries) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(entries[n])
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func run(t *testing.T, opts Opts) Result {
	t.Helper()
	res, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func failedFolders(res Result) []string {
	var out []string
	for _, f := range res.Failed {
		out = append(out, f.Folder)
	}
	return out
}

func TestRun_CreatesArchiveWithPagesAndComments(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	page := pngBytes(t)
	writeFile(t, filepath.Join(pages, "chap-0001/1.png"), page)
	writeFile(t, filepath.Join(pages, "chap-0001/2.png"), page)
	writeFile(t, filepath.Join(pages, "chap-0001/10.png"), page)
	writeFile(t, filepath.Join(pages, "chap-0001/notes.txt"), []byte("not a page"))
	writeFile(t, filepath.Join(pages, "chap-0002-5/a.png"), page)
	writeFile(t, filepath.Join(pages, "chap-0002-5/comments.json"),
		[]byte(`[{"page": 1, "name": "Reader", "body": "Hay quá ⭐",
		  "replies": [{"name": "Other", "to": "Reader", "body": "Đúng"}]}]`))

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if want := []string{"chap-0001", "chap-0002-5"}; !reflect.DeepEqual(res.Packed, want) {
		t.Errorf("packed %v, want %v", res.Packed, want)
	}
	if len(res.Skipped) != 0 || len(res.Failed) != 0 {
		t.Errorf("skipped %v, failed %v; want none", res.Skipped, res.Failed)
	}
	got := archiveEntries(t, filepath.Join(root, "Sample Manga.cbz"))
	want := []string{
		"chap-0001/001.avif", "chap-0001/002.avif", "chap-0001/003.avif",
		"chap-0002-5/001.avif", "chap-0002-5/001_comments.avif",
	}
	if !reflect.DeepEqual(names(got), want) {
		t.Fatalf("archive holds %v, want %v", names(got), want)
	}
	for n, b := range got {
		if pageformat.Sniff(b) != pageformat.AVIF {
			t.Errorf("%s is not AVIF", n)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(root, ".*")); len(left) != 0 {
		t.Errorf("left behind %v", left)
	}
}

func TestRun_NeverReplacesAChapterAndFollowsArchiveWidth(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	cbz := filepath.Join(root, "Sample Manga.cbz")
	existing := map[string][]byte{"chap-001/001.jpg": []byte("original bytes")}
	writeArchive(t, cbz, existing)
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0002/001.png"), pngBytes(t))

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if !reflect.DeepEqual(res.Packed, []string{"chap-002"}) || !reflect.DeepEqual(res.Skipped, []string{"chap-001"}) {
		t.Fatalf("packed %v skipped %v; want [chap-002] and [chap-001]", res.Packed, res.Skipped)
	}
	got := archiveEntries(t, cbz)
	if !bytes.Equal(got["chap-001/001.jpg"], existing["chap-001/001.jpg"]) {
		t.Error("existing chapter changed")
	}
	if want := []string{"chap-001/001.jpg", "chap-002/001.avif"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("archive holds %v, want %v", names(got), want)
	}
}

func TestRun_UnreadablePageFailsOnlyItsChapter(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0001/002.jpg"), []byte("not an image"))
	writeFile(t, filepath.Join(pages, "chap-0002/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0003/comments.json"), []byte(`[]`)) // no pages

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if want := []string{"chap-0001", "chap-0003"}; !reflect.DeepEqual(failedFolders(res), want) {
		t.Errorf("failed %v, want %v", failedFolders(res), want)
	}
	if !reflect.DeepEqual(res.Packed, []string{"chap-0002"}) {
		t.Errorf("packed %v, want [chap-0002]", res.Packed)
	}
	got := archiveEntries(t, filepath.Join(root, "Sample Manga.cbz"))
	if want := []string{"chap-0002/001.avif"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("archive holds %v, want %v", names(got), want)
	}
}

func TestRun_BadCommentsFileFailsChapter(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0001/comments.json"), []byte(`{`))

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if want := []string{"chap-0001"}; !reflect.DeepEqual(failedFolders(res), want) {
		t.Errorf("failed %v, want %v", failedFolders(res), want)
	}
	if _, err := os.Stat(filepath.Join(root, "Sample Manga.cbz")); !os.IsNotExist(err) {
		t.Errorf("archive was created: %v", err)
	}
}

func TestRun_NothingPackedLeavesArchiveAlone(t *testing.T) {
	pages, root := t.TempDir(), t.TempDir()
	cbz := filepath.Join(root, "Sample Manga.cbz")
	writeArchive(t, cbz, map[string][]byte{"chap-0001/001.jpg": []byte("original")})
	before, _ := os.ReadFile(cbz)
	info, _ := os.Stat(cbz)
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), []byte("x"))

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if !reflect.DeepEqual(res.Skipped, []string{"chap-0001"}) || len(res.Packed) != 0 {
		t.Fatalf("packed %v skipped %v", res.Packed, res.Skipped)
	}
	after, _ := os.ReadFile(cbz)
	info2, _ := os.Stat(cbz)
	if !bytes.Equal(before, after) || !info.ModTime().Equal(info2.ModTime()) {
		t.Error("archive was touched")
	}
}

func TestRun_FromToLimitsChapters(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	for _, ch := range []string{"chap-0001", "chap-0002", "chap-0002-5", "chap-0003"} {
		writeFile(t, filepath.Join(pages, ch, "001.png"), pngBytes(t))
	}

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root, From: 2, To: 2})

	if want := []string{"chap-0002"}; !reflect.DeepEqual(res.Packed, want) {
		t.Fatalf("packed %v, want %v", res.Packed, want)
	}
}

func TestRun_MissingPagesDirIsAnError(t *testing.T) {
	if _, err := Run(context.Background(), Opts{Name: "Sample Manga", PagesDir: filepath.Join(t.TempDir(), "nope"), Root: t.TempDir()}); err == nil {
		t.Fatal("want an error")
	}
}

func TestRun_TwoFoldersForOneChapterFailTheSecond(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-1/001.png"), pngBytes(t))

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	if len(res.Packed) != 1 || res.Packed[0] != "chap-0001" {
		t.Errorf("packed %v, want [chap-0001]", res.Packed)
	}
	if want := []string{"chap-0001"}; !reflect.DeepEqual(failedFolders(res), want) {
		t.Errorf("failed %v, want %v", failedFolders(res), want)
	}
}

func TestRun_CommentMediaIsDrawnNotPacked(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pages, "chap-0001/001.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0001/002.png"), pngBytes(t)) // comment image named like a page
	writeFile(t, filepath.Join(pages, "chap-0001/comments.json"),
		[]byte(`[{"page": 0, "name": "Reader", "body": "", "media": ["002.png", "gone.jpg"]}]`))
	var warn bytes.Buffer

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root, Warn: &warn})

	if !reflect.DeepEqual(res.Packed, []string{"chap-0001"}) || len(res.Failed) != 0 {
		t.Fatalf("packed %v failed %v; want chap-0001 packed", res.Packed, res.Failed)
	}
	got := archiveEntries(t, filepath.Join(root, "Sample Manga.cbz"))
	if want := []string{"chap-0001/001.avif", "chap-0001/zzz-comments.avif"}; !reflect.DeepEqual(names(got), want) {
		t.Fatalf("archive holds %v, want %v", names(got), want)
	}
	if !bytes.Contains(warn.Bytes(), []byte("gone.jpg skipped")) {
		t.Errorf("no warning for the missing image: %q", warn.String())
	}
}

// archiveOrder lists the archive's entries in stored order.
func archiveOrder(t *testing.T, p string) []string {
	t.Helper()
	zr, err := zip.OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out []string
	for _, f := range zr.File {
		out = append(out, f.Name)
	}
	return out
}

func TestRun_EachPageCommentsFollowThePage(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	for _, n := range []string{"1.png", "2.png", "3.png"} {
		writeFile(t, filepath.Join(pages, "chap-0001", n), pngBytes(t))
	}
	writeFile(t, filepath.Join(pages, "chap-0001/comments.json"), []byte(`[
	  {"page": 3, "name": "Reader", "body": "Trang ba"},
	  {"page": 0, "name": "Reader", "body": "Cả chương"},
	  {"page": 1, "name": "Reader", "body": "Trang một"}
	]`))
	writeFile(t, filepath.Join(pages, "chap-0002/1.png"), pngBytes(t)) // no comments
	writeFile(t, filepath.Join(pages, "chap-0003/1.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0003/comments.json"), []byte(`[{"page": 1, "name": "Reader", "body": "Chỉ trang"}]`))

	run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root})

	want := []string{
		"chap-0001/001.avif", "chap-0001/001_comments.avif", "chap-0001/002.avif",
		"chap-0001/003.avif", "chap-0001/003_comments.avif", "chap-0001/zzz-comments.avif",
		"chap-0002/001.avif",
		"chap-0003/001.avif", "chap-0003/001_comments.avif",
	}
	if got := archiveOrder(t, filepath.Join(root, "Sample Manga.cbz")); !reflect.DeepEqual(got, want) {
		t.Fatalf("archive order\n got  %v\n want %v", got, want)
	}
}

func TestRun_CommentsPastTheLastPageWarn(t *testing.T) {
	requireEncoder(t)
	pages, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(pages, "chap-0001/1.png"), pngBytes(t))
	writeFile(t, filepath.Join(pages, "chap-0001/comments.json"), []byte(`[{"page": 4, "name": "Reader", "body": "x"}]`))
	var warn bytes.Buffer

	res := run(t, Opts{Name: "Sample Manga", PagesDir: pages, Root: root, Warn: &warn})

	if len(res.Packed) != 1 || !bytes.Contains(warn.Bytes(), []byte("comments for page 4")) {
		t.Fatalf("packed %v, warnings %q", res.Packed, warn.String())
	}
	want := []string{"chap-0001/001.avif", "chap-0001/004_comments.avif"}
	if got := archiveOrder(t, filepath.Join(root, "Sample Manga.cbz")); !reflect.DeepEqual(got, want) {
		t.Fatalf("archive order %v, want %v", got, want)
	}
}
