package comments

import (
	"image"
	"image/color"
	"testing"
)

func solid(w, h int, c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func countColour(img image.Image, match func(r, g, b uint32) bool) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if match(r>>8, g>>8, bl>>8) {
				n++
			}
		}
	}
	return n
}

func isBlue(r, g, b uint32) bool { return b > 200 && r < 40 && g < 40 }
func isRed(r, g, b uint32) bool  { return r > 180 && g < 90 && b < 90 }

func TestRender_MediaShowsBelowText(t *testing.T) {
	blue := color.RGBA{0, 0, 255, 255}
	plain := renderPNG(t, []Comment{{Name: "Reader", Body: "Hay quá"}})
	withMedia := renderPNG(t, []Comment{{Name: "Reader", Body: "Hay quá", Media: []image.Image{solid(60, 40, blue)}}})
	if withMedia.Bounds().Dy() <= plain.Bounds().Dy() {
		t.Errorf("height with media %d, without %d; want taller", withMedia.Bounds().Dy(), plain.Bounds().Dy())
	}
	// A 60x40 image is drawn at its own size, never upscaled.
	if n := countColour(withMedia, isBlue); n < 55*35 || n > 61*41 {
		t.Errorf("%d blue pixels, want about 60x40", n)
	}
}

func TestRender_MediaOnlyComment(t *testing.T) {
	img := renderPNG(t, []Comment{{Name: "Reader", Media: []image.Image{solid(30, 30, color.RGBA{0, 0, 255, 255})}}})
	if countColour(img, isBlue) == 0 {
		t.Fatal("media not drawn")
	}
}

func TestRender_ReplyMediaAndNilMedia(t *testing.T) {
	img := renderPNG(t, []Comment{{Name: "Reader", Body: "a", Replies: []Comment{
		{Name: "Other", Body: "b", Media: []image.Image{nil, solid(30, 30, color.RGBA{0, 0, 255, 255})}},
	}}})
	if countColour(img, isBlue) == 0 {
		t.Fatal("reply media not drawn")
	}
}

func TestFitMedia(t *testing.T) {
	tests := []struct {
		w, h, maxW int
		want       image.Point
	}{
		{60, 40, 900, image.Pt(60, 40)},       // small: own size
		{2000, 1000, 900, image.Pt(440, 220)}, // capped by height
		{3000, 300, 900, image.Pt(900, 90)},   // capped by width
		{0, 0, 900, image.Pt(0, 0)},
	}
	for _, tc := range tests {
		if got := fitMedia(image.Rect(0, 0, tc.w, tc.h), tc.maxW); got != tc.want {
			t.Errorf("fitMedia(%dx%d, %d) = %v, want %v", tc.w, tc.h, tc.maxW, got, tc.want)
		}
	}
}

// Symbols below U+1F000 that the font lacks come from Twemoji.
func TestRender_SymbolsFromTwemoji(t *testing.T) {
	for _, s := range []string{"\u2764\ufe0f", "\u2665"} {
		img := renderPNG(t, []Comment{{Name: "Reader", Body: "Hay " + s}})
		if countColour(img, isRed) < 20 {
			t.Errorf("%q not drawn as a red Twemoji heart", s)
		}
	}
	img := renderPNG(t, []Comment{{Name: "Reader", Body: "a", LikeCount: 3}})
	if countColour(img, isRed) < 10 {
		t.Error("like-count heart not drawn from Twemoji")
	}
}
