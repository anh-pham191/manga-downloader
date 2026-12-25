package pageformat

import (
	"image"
	"image/color/palette"
	"os"
	"testing"
)

func TestSniff(t *testing.T) {
	webp, err := os.ReadFile("testdata/tiny.webp")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   []byte
		want Format
	}{
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10}, JPEG},
		{"png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0}, PNG},
		{"gif89a", []byte("GIF89a\x01\x00"), GIF},
		{"gif87a", []byte("GIF87a\x01\x00"), GIF},
		// The source serves WebP under a .jpg name; only the bytes count.
		{"webp fixture served as jpg", webp, WebP},
		{"webp header", []byte("RIFF\x10\x00\x00\x00WEBPVP8 "), WebP},
		{"avif major brand", []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00mif1"), AVIF},
		{"avis major brand", []byte("\x00\x00\x00\x1cftypavis\x00\x00\x00\x00mif1"), AVIF},
		{"avif compatible brand", []byte("\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00avif"), AVIF},
		{"heic is not avif", []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1"), Unknown},
		{"riff wave", []byte("RIFF\x10\x00\x00\x00WAVEfmt "), Unknown},
		{"html error body", []byte("<!DOCTYPE html><html>"), Unknown},
		{"short", []byte{0xFF, 0xD8}, Unknown},
		{"empty", nil, Unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Sniff(c.in); got != c.want {
				t.Fatalf("Sniff = %v, want %v", got, c.want)
			}
		})
	}
}

func TestDecodeStill(t *testing.T) {
	if _, err := DecodeStill(fixture(t, "tiny.webp")); err != nil {
		t.Errorf("webp: %v", err)
	}
	if _, err := DecodeStill(pngBytes(t)); err != nil {
		t.Errorf("png: %v", err)
	}
	img, err := DecodeStill(offsetGIF(t))
	if err != nil {
		t.Fatalf("gif: %v", err)
	}
	if b := img.Bounds(); b != image.Rect(0, 0, 20, 10) {
		t.Errorf("gif bounds %v, want the 20x10 logical screen", b)
	}
	r1, g1, b1, _ := img.At(6, 3).RGBA()
	r2, g2, b2, _ := palette.Plan9[1].RGBA()
	if r1 != r2 || g1 != g2 || b1 != b2 {
		t.Error("gif pixel is not from the first frame")
	}
	if _, err := DecodeStill([]byte("not an image")); err == nil {
		t.Error("want an error for bytes that are not an image")
	}
}
