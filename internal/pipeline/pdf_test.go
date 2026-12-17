package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/gdrive"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/pdfpages"
	"github.com/anhpham/downloader/internal/site"
)

// requirePoppler skips a test that needs poppler when it is not
// installed.
func requirePoppler(t *testing.T) {
	t.Helper()
	if err := pdfpages.CheckTools(); err != nil {
		t.Skip(err)
	}
}

// onePagePDF is a minimal PDF whose single page is the JPEG drawn over
// the whole page.
func onePagePDF(jpg []byte) []byte {
	const w, h = 16, 24
	content := fmt.Sprintf("q %d 0 0 %d 0 0 cm /Im0 Do Q\n", w, h)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>", w, h),
		fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream", w, h, len(jpg), jpg),
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, body := range objs {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// pdfSite lists one chapter whose pages are the given Drive PDF links.
type pdfSite struct{ refs []site.ImageRef }

func (s *pdfSite) ListChapters(context.Context, string) ([]site.Chapter, error) {
	return []site.Chapter{{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/"}}, nil
}
func (s *pdfSite) ChapterImages(context.Context, site.Chapter) ([]site.ImageRef, error) {
	return s.refs, nil
}
func (s *pdfSite) Search(context.Context, string, string) ([]site.SearchHit, error) {
	return nil, nil
}

// driveFetcher answers Drive download requests by file id, and fails the
// test on any request that would reach a comments endpoint.
type driveFetcher struct {
	t      *testing.T
	bodies map[string][]byte // file id -> body
}

func (f *driveFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	u, err := url.Parse(req.URL)
	if err != nil || u.Host != "drive.google.com" {
		f.t.Errorf("unexpected GET %s", req.URL)
		return nil, errors.New("unexpected request")
	}
	body, ok := f.bodies[u.Query().Get("id")]
	if !ok {
		return nil, errors.New("no such file")
	}
	return &fetcher.Response{Body: body}, nil
}

func (f *driveFetcher) Post(_ context.Context, req fetcher.Request, _ url.Values) (*fetcher.Response, error) {
	f.t.Errorf("unexpected POST %s", req.URL)
	return nil, errors.New("unexpected request")
}

func driveRef(id string) site.ImageRef {
	return site.ImageRef{
		URL:     "https://drive.google.com/file/d/" + id + "/preview",
		Referer: "https://example.com/manga/sample-manga/tap-1/",
		Kind:    site.KindPDF,
	}
}

func TestExecuteTask_PDFChapterBecomesAVIFPages(t *testing.T) {
	requireEncoder(t)
	requirePoppler(t)
	scratch := t.TempDir()
	f := &driveFetcher{t: t, bodies: map[string][]byte{
		"part1": onePagePDF(testJPEG(t)),
		"part2": onePagePDF(testJPEG(t)),
	}}
	s := &pdfSite{refs: []site.ImageRef{driveRef("part1"), driveRef("part2")}}
	task := Task{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/", Folder: "chap-0001", Kind: Both}
	opts := Opts{Site: s, Fetcher: f, NoComments: true}

	missing, err := executeTask(context.Background(), task, scratch, opts, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Fatalf("missing = %d, want 0", missing)
	}
	// Each part's pages continue the numbering of the part before it.
	assertOnlyAVIF(t, filepath.Join(scratch, "chap-0001"),
		[]string{".ok", layout.ImageName(1, "avif"), layout.ImageName(2, "avif")})
}

func TestExecuteTask_DriveRefusalFailsChapter(t *testing.T) {
	scratch := t.TempDir()
	quota := []byte("<html><head><title>Google Drive - Quota exceeded</title></head><body>Too many users</body></html>")
	f := &driveFetcher{t: t, bodies: map[string][]byte{"busy": quota}}
	s := &pdfSite{refs: []site.ImageRef{driveRef("busy")}}
	task := Task{Number: "1", URL: "https://example.com/manga/sample-manga/tap-1/", Folder: "chap-0001", Kind: Both}
	opts := Opts{Site: s, Fetcher: f, NoComments: true}

	_, err := executeTask(context.Background(), task, scratch, opts, func() {})
	if !errors.Is(err, gdrive.ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
	if errors.Is(err, fetcher.ErrCloudflareExpired) {
		t.Fatal("a Drive refusal must not read as Cloudflare expiry")
	}
	if _, serr := os.Stat(filepath.Join(scratch, "chap-0001", ".ok")); !os.IsNotExist(serr) {
		t.Fatalf(".ok written for a refused chapter (stat err %v)", serr)
	}
	entries, _ := os.ReadDir(filepath.Join(scratch, "chap-0001"))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			t.Errorf("refused chapter left page %s", e.Name())
		}
	}
}
