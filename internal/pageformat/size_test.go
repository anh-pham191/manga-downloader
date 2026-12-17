package pageformat

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tallPNG is a w x h grey PNG. A flat image compresses to a few
// kilobytes even at tens of thousands of rows.
func tallPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = 200
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestConvertDir_OversizedPagesKeepOriginal(t *testing.T) {
	bin := skipWithoutEncoder(t)
	for _, name := range []string{"001.png", "zzz-comments.png"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			original := tallPNG(t, 10, maxSide+1)
			writeFile(t, filepath.Join(dir, name), original)

			skipped, err := convertDir(context.Background(), bin, dir)
			if err != nil {
				t.Fatalf("convertDir: %v", err)
			}
			if len(skipped) != 1 || skipped[0].Name != name || !skipped[0].Kept {
				t.Fatalf("skipped = %+v, want %s kept", skipped, name)
			}
			if msg := skipped[0].Err; msg == nil || !strings.Contains(msg.Error(), "too large for AVIF (10x16385)") {
				t.Fatalf("cause = %v, want it to name the size", msg)
			}
			assertNames(t, dir, []string{name})
			if !bytes.Equal(readFile(t, filepath.Join(dir, name)), original) {
				t.Fatal("the original page bytes were changed")
			}
		})
	}
}

func TestConvertDir_PageAtMaxSideConverts(t *testing.T) {
	skipWithoutEncoder(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "001.png"), tallPNG(t, 10, maxSide))

	skipped, err := ConvertDir(context.Background(), dir)
	if err != nil {
		t.Fatalf("ConvertDir: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", skipped)
	}
	assertNames(t, dir, []string{"001.avif"})
	if w, h := decodedSize(t, filepath.Join(dir, "001.avif")); w != 10 || h != maxSide {
		t.Fatalf("decoded to %dx%d, want 10x%d", w, h, maxSide)
	}
}

// garbageEncoder is a stand-in avifenc that exits 0 but writes bytes
// that are not an AVIF of the source, as a broken encoder could.
func garbageEncoder(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "avifenc")
	// The output path is the last argument.
	script := "#!/bin/sh\nfor last; do :; done\nprintf 'not an avif' > \"$last\"\n"
	writeFile(t, bin, []byte(script))
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestConvertDir_UnverifiableOutputKeepsOriginal(t *testing.T) {
	dir := t.TempDir()
	original := pngBytes(t)
	writeFile(t, filepath.Join(dir, "001.png"), original)

	skipped, err := convertDir(context.Background(), garbageEncoder(t), dir)
	if err != nil {
		t.Fatalf("convertDir: %v", err)
	}
	if len(skipped) != 1 || !skipped[0].Kept {
		t.Fatalf("skipped = %+v, want 001.png kept", skipped)
	}
	assertNames(t, dir, []string{"001.png"})
	if !bytes.Equal(readFile(t, filepath.Join(dir, "001.png")), original) {
		t.Fatal("the original page bytes were changed")
	}
}

func TestAVIFExtent_ReadsRealEncoderOutput(t *testing.T) {
	bin := skipWithoutEncoder(t)
	w, h, ok := avifExtent(avifBytes(t, bin))
	if !ok || w != 24 || h != 24 {
		t.Fatalf("avifExtent = %d, %d, %v; want 24, 24, true", w, h, ok)
	}
}

func TestAVIFExtent_RejectsBadBytes(t *testing.T) {
	bin := skipWithoutEncoder(t)
	good := avifBytes(t, bin)
	ispeAt := bytes.Index(good, []byte("ispe"))
	if ispeAt < 0 {
		t.Fatal("real avifenc output has no ispe box")
	}
	// A box whose size runs past the end of the data.
	overrun := append([]byte{}, good...)
	binary.BigEndian.PutUint32(overrun[0:4], uint32(len(good)+1))

	cases := map[string][]byte{
		"empty":            nil,
		"text":             []byte("not an avif"),
		"cut before ispe":  good[:ispeAt],
		"cut inside ispe":  good[:ispeAt+8],
		"oversized header": overrun,
	}
	for label, b := range cases {
		if w, h, ok := avifExtent(b); ok {
			t.Errorf("%s: avifExtent = %d, %d, true; want not ok", label, w, h)
		}
	}
}
