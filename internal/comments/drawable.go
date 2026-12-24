package comments

import (
	"bytes"
	"strings"
	"sync"
	"unicode"

	gtfont "github.com/go-text/typesetting/font"
	"github.com/rivo/uniseg"
	"golang.org/x/text/unicode/norm"
)

var (
	glyphFacesOnce sync.Once
	glyphFaces     []*gtfont.Face
)

// DropUndrawable returns s, NFC-composed, keeping only what Render can
// draw: characters both embedded fonts hold a glyph for, emoji the
// Twemoji bundle has (looksLikeEmoji: from U+1F000 up, and symbols such
// as U+2764 heart and U+2B50 star that the fonts lack), and line breaks.
// Anything else would be drawn as a box, so it is removed. Tabs become
// spaces; other control characters are removed. Emote placeholders are removed too,
// so it suits text that carries no Comment.Emotes.
func DropUndrawable(s string) string {
	faces := loadGlyphFaces()
	var b strings.Builder
	g := uniseg.NewGraphemes(norm.NFC.String(s))
	for g.Next() {
		cluster := g.Str()
		if looksLikeEmoji(cluster) {
			if _, ok := twemojiPNG(emojiKey(cluster)); ok {
				b.WriteString(cluster)
			}
			continue
		}
		for _, r := range cluster {
			switch {
			case r == '\n':
				b.WriteRune(r)
			case r == '\t':
				b.WriteRune(' ')
			case !unicode.IsControl(r) && !isPUA(r) && hasGlyph(faces, r):
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// fontHas reports whether both embedded fonts can draw r.
func fontHas(r rune) bool { return hasGlyph(loadGlyphFaces(), r) }

func hasGlyph(faces []*gtfont.Face, r rune) bool {
	for _, f := range faces {
		if _, ok := f.NominalGlyph(r); !ok {
			return false
		}
	}
	return len(faces) > 0
}

// loadGlyphFaces parses the regular (bodies) and bold (names) fonts once.
// The fonts are embedded, so a parse failure leaves the list empty and
// DropUndrawable keeps only emoji and line breaks.
func loadGlyphFaces() []*gtfont.Face {
	glyphFacesOnce.Do(func() {
		for _, ttf := range [][]byte{notoRegularTTF, notoBoldTTF} {
			f, err := gtfont.ParseTTF(bytes.NewReader(ttf))
			if err != nil {
				glyphFaces = nil
				return
			}
			glyphFaces = append(glyphFaces, f)
		}
	})
	return glyphFaces
}
