// Package pageformat turns a chapter folder's pages into AVIF.
//
// It decides each page's real format from its bytes, encodes it with
// avifenc, and replaces the source file with <stem>.avif. It knows
// nothing about fetching, staging or archives.
package pageformat

import "bytes"

// Format is a page's real image format, decided from its bytes.
type Format int

const (
	Unknown Format = iota
	JPEG
	PNG
	GIF
	WebP
	AVIF
)

func (f Format) String() string {
	switch f {
	case JPEG:
		return "JPEG"
	case PNG:
		return "PNG"
	case GIF:
		return "GIF"
	case WebP:
		return "WebP"
	case AVIF:
		return "AVIF"
	}
	return "unknown"
}

var (
	jpegMagic = []byte{0xFF, 0xD8, 0xFF}
	pngMagic  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}
	gifMagic  = []byte("GIF8")
)

// Sniff identifies an image by its magic bytes. File extensions are
// never consulted: the source serves WebP under .jpg names, and a URL's
// extension says nothing about what the server actually sent.
func Sniff(b []byte) Format {
	switch {
	case bytes.HasPrefix(b, jpegMagic):
		return JPEG
	case bytes.HasPrefix(b, pngMagic):
		return PNG
	case bytes.HasPrefix(b, gifMagic):
		return GIF
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return WebP
	case isAVIF(b):
		return AVIF
	}
	return Unknown
}

// isAVIF reads the leading ISO-BMFF ftyp box and accepts an avif/avis
// major brand, or either one among the compatible brands.
func isAVIF(b []byte) bool {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return false
	}
	size := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if size < 16 || size > len(b) {
		size = len(b)
	}
	if isAVIFBrand(b[8:12]) {
		return true
	}
	// Bytes 12..16 are the minor version; compatible brands follow.
	for i := 16; i+4 <= size; i += 4 {
		if isAVIFBrand(b[i : i+4]) {
			return true
		}
	}
	return false
}

func isAVIFBrand(brand []byte) bool {
	s := string(brand)
	return s == "avif" || s == "avis"
}
