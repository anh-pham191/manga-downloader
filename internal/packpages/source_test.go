package packpages

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestScan_ChaptersAndPagesInOrder(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{
		"chap-0002/10.png", "chap-0002/2.JPG", "chap-0002/1.jpeg", "chap-0002/notes.txt",
		"chap-0002/comments.json", "chap-0002/.DS_Store", "chap-0002/3.webp",
		"chap-0046-5/001.jpg",
		"extras/001.jpg", "chap-x/001.jpg", "readme.txt",
	} {
		writeFile(t, filepath.Join(dir, f), []byte("x"))
	}
	got, err := scan(dir)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	want := []sourceChapter{
		{Dir: "chap-0002", Number: "2", Pages: []string{"1.jpeg", "2.JPG", "3.webp", "10.png"}},
		{Dir: "chap-0046-5", Number: "46.5", Pages: []string{"001.jpg"}},
	}
	for i := range got {
		got[i].Path = ""
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestInRange(t *testing.T) {
	tests := []struct {
		number   string
		from, to int
		want     bool
	}{
		{"5", 0, 0, true},
		{"5", 5, 5, true},
		{"4.5", 5, 0, false},
		{"5.5", 0, 5, false},
		{"5.5", 5, 6, true},
	}
	for _, tc := range tests {
		if got := inRange(tc.number, tc.from, tc.to); got != tc.want {
			t.Errorf("inRange(%q, %d, %d) = %v, want %v", tc.number, tc.from, tc.to, got, tc.want)
		}
	}
}
