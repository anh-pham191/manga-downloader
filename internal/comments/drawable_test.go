package comments

import (
	"bytes"
	"testing"
)

func TestDropUndrawable(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"vietnamese text is kept", "Tiếng Việt: ế ề ệ “hay” …", "Tiếng Việt: ế ề ệ “hay” …"},
		{"twemoji emoji is kept", "Hay quá 😀", "Hay quá 😀"},
		{"skin-tone emoji is kept whole", "👍🏽 ok", "👍🏽 ok"},
		{"symbols the font lacks come from Twemoji and are kept", "Hay\u2764\ufe0f quá\u2728\u263a", "Hay\u2764\ufe0f quá\u2728\u263a"},
		{"a character neither can draw is dropped", "a\u6f22b", "ab"},
		{"emoji missing from the bundle is dropped", "a\U0001FAEAb", "ab"},
		{"emote placeholder is dropped", "a" + string(emoteRune(0)) + "b", "ab"},
		{"newlines are kept, tabs become spaces, CR is dropped", "một\r\nhai\tba", "một\nhai ba"},
		{"decomposed Vietnamese is composed first", "Vie\u0302\u0323t", "Việt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DropUndrawable(tc.in); got != tc.want {
				t.Errorf("DropUndrawable(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A character the fonts cannot draw renders as a box; once dropped, the
// page is the same as one written without it.
func TestDropUndrawable_RendersWithoutBoxes(t *testing.T) {
	render := func(body string) []byte {
		t.Helper()
		var buf bytes.Buffer
		if err := Render([]Comment{{Name: "Reader", Body: body}}, &buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	plain := render("Hay quá")
	raw := "Hay quá\U0001FAEA"
	if bytes.Equal(render(raw), plain) {
		t.Fatal("raw text rendered the same as plain text; the test no longer shows the box it guards against")
	}
	if !bytes.Equal(render(DropUndrawable(raw)), plain) {
		t.Fatal("cleaned text still renders differently from plain text")
	}
}
