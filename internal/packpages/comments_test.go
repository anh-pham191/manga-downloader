package packpages

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/comments"
)

func TestBuildComments_SplitsChapterAndPages(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "comments.json")
	writeFile(t, p, []byte(`[
	  {"page": 3, "name": "Reader B", "body": "Trang này đẹp"},
	  {"page": 0, "name": "Reader A", "body": "Chương hay",
	   "replies": [{"name": "Reader C", "to": "Reader A", "body": "Đồng ý ⭐"}]},
	  {"page": 1, "name": "Reader D", "body": "Mở đầu 😀"},
	  {"page": 3, "name": "Reader E", "body": "Cũng thấy vậy"}
	]`))
	in, err := readComments(p)
	if err != nil {
		t.Fatalf("readComments: %v", err)
	}
	chapter, pages := buildComments(in, sourceChapter{Dir: "chap-0001", Path: dir}, nil)
	wantChapter := []comments.Comment{
		{Name: "Reader A", Body: "Chương hay", Replies: []comments.Comment{
			{Name: "Reader C", ReplyTo: "Reader A", Body: "Đồng ý ⭐"},
		}},
	}
	// No "[Trang N]" prefix: a page's comments sit right after the page.
	wantPages := map[int][]comments.Comment{
		1: {{Name: "Reader D", Body: "Mở đầu 😀"}},
		3: {{Name: "Reader B", Body: "Trang này đẹp"}, {Name: "Reader E", Body: "Cũng thấy vậy"}},
	}
	if !reflect.DeepEqual(chapter, wantChapter) {
		t.Errorf("chapter got  %+v\nwant %+v", chapter, wantChapter)
	}
	if !reflect.DeepEqual(pages, wantPages) {
		t.Errorf("pages got  %+v\nwant %+v", pages, wantPages)
	}
}

func TestLoadComments_MissingFileIsNoComments(t *testing.T) {
	got, err := readComments(filepath.Join(t.TempDir(), "comments.json"))
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want no comments and no error", got, err)
	}
}

func TestLoadComments_Rejects(t *testing.T) {
	for name, body := range map[string]string{
		"invalid json":  `[{"page": 1,`,
		"negative page": `[{"page": -1, "name": "a", "body": "b"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "comments.json")
			writeFile(t, p, []byte(body))
			if _, err := readComments(p); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func writeFile(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func gifBytes(t *testing.T) []byte {
	t.Helper()
	frame := image.NewPaletted(image.Rect(0, 0, 12, 8), palette.Plan9)
	g := &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{10, 10}}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBuildComments_MediaLoadedAndBadOnesWarned(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sticker.png"), pngBytes(t))
	writeFile(t, filepath.Join(dir, "reaction.gif"), gifBytes(t))
	writeFile(t, filepath.Join(dir, "broken.png"), []byte("not an image"))
	in := []jsonComment{{
		Page: 2, Name: "Reader", Media: []string{"sticker.png", "missing.png", "../outside.png", "broken.png"},
		Replies: []jsonReply{{Name: "Other", To: "Reader", Body: "ừ", Media: []string{"reaction.gif"}}},
	}}
	var warn bytes.Buffer
	_, pages := buildComments(in, sourceChapter{Dir: "chap-0001", Path: dir}, &warn)
	got := pages[2]

	if len(got) != 1 || len(got[0].Media) != 1 || got[0].Media[0].Bounds().Dx() != 16 {
		t.Fatalf("comment media = %+v, want the one 16px-wide sticker", got)
	}
	if got[0].Body != "" {
		t.Errorf("body %q, want none", got[0].Body)
	}
	if r := got[0].Replies; len(r) != 1 || len(r[0].Media) != 1 || r[0].Media[0].Bounds() != image.Rect(0, 0, 12, 8) {
		t.Fatalf("reply media = %+v, want the GIF's first frame", r)
	}
	for _, name := range []string{"missing.png", "../outside.png", "broken.png"} {
		if !strings.Contains(warn.String(), "chap-0001: comment image "+name+" skipped") {
			t.Errorf("no warning for %s in %q", name, warn.String())
		}
	}
}

// A comment with nothing to show (no drawable text, no image) is left out,
// and a page whose comments are all left out gets no comments page.
func TestBuildComments_DropsCommentsWithNothingToShow(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sticker.png"), pngBytes(t))
	in := []jsonComment{
		{Page: 2, Name: "Reader A", Body: "Hay quá"},
		{Page: 3, Name: "", Body: ""},
		{Page: 4, Name: "Reader B", Body: "漢字"},
		{Page: 5, Name: "Reader C", Body: "", Media: []string{"missing.png"}},
		{Page: 6, Name: "Reader D", Body: "", Media: []string{"sticker.png"}},
		{Page: 7, Name: "Reader E", Body: "", Replies: []jsonReply{{Name: "Reader F", Body: "ừ"}}},
		{Page: 8, Name: "Reader G", Body: "Được", Replies: []jsonReply{{Name: "Reader H", Body: "  "}}},
		{Page: 0, Name: "Reader I", Body: "   "},
	}
	chapter, pages := buildComments(in, sourceChapter{Dir: "chap-0001", Path: dir}, io.Discard)
	if len(chapter) != 0 {
		t.Errorf("chapter comments = %+v, want none", chapter)
	}
	var got []int
	for p := range pages {
		got = append(got, p)
	}
	sort.Ints(got)
	if want := []int{2, 6, 7, 8}; !reflect.DeepEqual(got, want) {
		t.Errorf("pages with comments = %v, want %v", got, want)
	}
	if r := pages[8][0].Replies; len(r) != 0 {
		t.Errorf("blank reply kept: %+v", r)
	}
}
