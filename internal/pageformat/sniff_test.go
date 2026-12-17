package pageformat

import (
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
