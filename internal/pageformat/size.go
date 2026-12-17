package pageformat

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"image"
	"os"
)

// maxSide is the longest side, in pixels, a page may have to be
// encoded. avifenc writes taller images without complaint, but libavif
// refuses to decode a side past 32768 px by default ("dimensions are
// too large"), and readers struggle well before that, so pages stay
// well clear: anything larger keeps its original format.
const maxSide = 16384

// imageSize reads a page's pixel size from its header without decoding
// it. For a GIF that is the logical screen, which is what gets encoded.
// ok is false when the header cannot be read; the page then takes the
// normal path, where a bad image becomes a notice.
func imageSize(path string) (w, h int, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	// JPEG, PNG, GIF and (through x/image/webp) WebP are registered.
	cfg, _, err := image.DecodeConfig(bufio.NewReader(f))
	if err != nil {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// verifyOutput confirms that dst, which avifenc reported writing from
// src, is an AVIF whose image is the size of src. When src's size
// cannot be read, an AVIF of any size is accepted.
func verifyOutput(src, dst string) error {
	b, err := os.ReadFile(dst)
	if err != nil {
		return ioError{err}
	}
	gotW, gotH, ok := avifExtent(b)
	if !ok {
		return fmt.Errorf("avifenc wrote output that is not a readable AVIF")
	}
	if w, h, known := imageSize(src); known && (w != gotW || h != gotH) {
		return fmt.Errorf("avifenc wrote a %dx%d AVIF for a %dx%d image", gotW, gotH, w, h)
	}
	return nil
}

// avifExtent returns the width and height in the first 'ispe' (image
// spatial extents) property of an AVIF, found at meta > iprp > ipco.
// ok is false for anything that is not a well-formed box tree holding
// one.
func avifExtent(b []byte) (w, h int, ok bool) {
	meta, ok := findBox(b, "meta")
	// meta is a full box: version and flags come before its children.
	if !ok || len(meta) < 4 {
		return 0, 0, false
	}
	iprp, ok := findBox(meta[4:], "iprp")
	if !ok {
		return 0, 0, false
	}
	ipco, ok := findBox(iprp, "ipco")
	if !ok {
		return 0, 0, false
	}
	ispe, ok := findBox(ipco, "ispe")
	// Version and flags, then 32-bit width and height.
	if !ok || len(ispe) < 12 {
		return 0, 0, false
	}
	w = int(binary.BigEndian.Uint32(ispe[4:8]))
	h = int(binary.BigEndian.Uint32(ispe[8:12]))
	return w, h, w > 0 && h > 0
}

// findBox returns the payload of the first box of type typ among the
// boxes laid end to end in b. A box whose header or size runs past the
// end of b ends the search unsuccessfully.
func findBox(b []byte, typ string) ([]byte, bool) {
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b[0:4]))
		header := uint64(8)
		switch size {
		case 0: // the box runs to the end of the data
			size = uint64(len(b))
		case 1: // a 64-bit size follows the type
			if len(b) < 16 {
				return nil, false
			}
			size = binary.BigEndian.Uint64(b[8:16])
			header = 16
		}
		if size < header || size > uint64(len(b)) {
			return nil, false
		}
		if string(b[4:8]) == typ {
			return b[header:size], true
		}
		b = b[size:]
	}
	return nil, false
}
