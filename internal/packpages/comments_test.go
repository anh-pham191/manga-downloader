package packpages

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/anhpham/downloader/internal/comments"
)

func TestLoadComments_OrderPrefixAndReplies(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "comments.json")
	writeFile(t, p, []byte(`[
	  {"page": 3, "name": "Reader B", "body": "Trang này đẹp"},
	  {"page": 0, "name": "Reader A", "body": "Chương hay",
	   "replies": [{"name": "Reader C", "to": "Reader A", "body": "Đồng ý ⭐"}]},
	  {"page": 1, "name": "Reader D", "body": "Mở đầu 😀"},
	  {"page": 3, "name": "Reader E", "body": "Cũng thấy vậy"}
	]`))
	got, err := loadComments(p)
	if err != nil {
		t.Fatalf("loadComments: %v", err)
	}
	want := []comments.Comment{
		{Name: "Reader A", Body: "Chương hay", Replies: []comments.Comment{
			{Name: "Reader C", ReplyTo: "Reader A", Body: "Đồng ý "},
		}},
		{Name: "Reader D", Body: "[Trang 1] Mở đầu 😀"},
		{Name: "Reader B", Body: "[Trang 3] Trang này đẹp"},
		{Name: "Reader E", Body: "[Trang 3] Cũng thấy vậy"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestLoadComments_MissingFileIsNoComments(t *testing.T) {
	got, err := loadComments(filepath.Join(t.TempDir(), "comments.json"))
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
			if _, err := loadComments(p); err == nil {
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
