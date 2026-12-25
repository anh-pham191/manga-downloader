package pageformat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/webp"

	"github.com/anhpham/downloader/internal/comments"
)

// SkippedPage is a page that did not become AVIF. When its bytes are
// not a readable image, its slot now holds a notice page saying so.
// When the image is readable but the encoder rejected it, Kept is true
// and the original file stays in place unchanged.
type SkippedPage struct {
	Name string // original file name in the chapter folder
	Err  error
	Kept bool
}

// ioError marks a filesystem failure, which fails the chapter rather
// than turning the page into a notice.
type ioError struct{ err error }

func (e ioError) Error() string { return e.err.Error() }
func (e ioError) Unwrap() error { return e.err }

// encodeRejected marks a page that decoded as an image but that avifenc
// still would not encode. The bytes are fine, so the original is kept.
type encodeRejected struct{ err error }

func (e encodeRejected) Error() string { return e.err.Error() }
func (e encodeRejected) Unwrap() error { return e.err }

// ErrStemClash means two pages in a folder share a stem and would both
// become <stem>.avif. It is a fault in the folder's contents, not the
// filesystem, so a caller may discard the folder and fetch it again.
var ErrStemClash = errors.New("pages share a stem")

// ConvertDir replaces every page in dir with <stem>.avif.
//
// Every regular file is a page except .ok, .done, *.part and dotfiles;
// its format comes from Sniff, never from its name. AVIF pages are left
// as they are and need no encoder slot, so a second pass changes
// nothing and cannot fail on a cancelled context. Bytes that are not a
// readable image are replaced by a notice page; a readable image the
// encoder rejects keeps its original bytes. Both are reported in the
// returned slice: one bad image does not fail a chapter. Only a missing
// encoder, a cancelled context, two pages sharing a stem or a
// filesystem error is returned as an error.
func ConvertDir(ctx context.Context, dir string) ([]SkippedPage, error) {
	bin, err := encoder()
	if err != nil {
		return nil, err
	}
	return convertDir(ctx, bin, dir)
}

func convertDir(ctx context.Context, bin, dir string) ([]SkippedPage, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names, err := pageNames(entries)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		skipped  []SkippedPage
		firstErr error
	)
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
	}
	for _, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sk, err := convertPage(ctx, bin, dir, name)
			if err != nil {
				fail(fmt.Errorf("convert %s: %w", name, err))
				return
			}
			if sk != nil {
				mu.Lock()
				skipped = append(skipped, *sk)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Name < skipped[j].Name })
	return skipped, nil
}

// pageNames returns the pages among entries. Each page is written to
// <stem>.avif, so two pages whose stems match (ignoring case, for
// case-insensitive volumes) would race for one output file: 001.jpg
// next to 001.png, or 005.jpg next to 005.avif. That is refused before
// anything is touched.
func pageNames(entries []os.DirEntry) ([]string, error) {
	byStem := map[string][]string{}
	var names []string
	for _, e := range entries {
		if !isPage(e) {
			continue
		}
		name := e.Name()
		key := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		byStem[key] = append(byStem[key], name)
		names = append(names, name)
	}
	for _, group := range byStem {
		if len(group) > 1 {
			sort.Strings(group)
			stem := strings.TrimSuffix(group[0], filepath.Ext(group[0]))
			return nil, fmt.Errorf("%w: %s share the stem %q and would both become %s.avif",
				ErrStemClash, strings.Join(group, ", "), stem, stem)
		}
	}
	return names, nil
}

func isPage(e os.DirEntry) bool {
	name := e.Name()
	switch {
	case !e.Type().IsRegular():
		return false
	case name == ".ok" || name == ".done":
		return false
	case strings.HasPrefix(name, "."), strings.HasSuffix(name, ".part"):
		return false
	}
	return true
}

func convertPage(ctx context.Context, bin, dir, name string) (*SkippedPage, error) {
	src := filepath.Join(dir, name)
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	out := filepath.Join(dir, stem+".avif")
	part := out + ".part"
	defer os.Remove(part)

	head, err := readHead(src, 64)
	if err != nil {
		return nil, err
	}
	format := Sniff(head)
	if format == AVIF {
		if src == out {
			return nil, nil
		}
		return nil, os.Rename(src, out)
	}

	if w, h, ok := imageSize(src); ok && (w > maxSide || h > maxSide) {
		return &SkippedPage{Name: name, Kept: true,
			Err: fmt.Errorf("too large for AVIF (%dx%d), original kept", w, h)}, nil
	}

	if err := acquireSlot(ctx); err != nil {
		return nil, err
	}
	defer releaseSlot()

	var skipped *SkippedPage
	if encErr := encodePage(ctx, bin, src, format, part); encErr != nil {
		var (
			ioe      ioError
			rejected encodeRejected
		)
		switch {
		case ctx.Err() != nil || errors.As(encErr, &ioe):
			return nil, encErr
		case errors.As(encErr, &rejected):
			return &SkippedPage{Name: name, Kept: true,
				Err: fmt.Errorf("could not be encoded, original kept: %w", encErr)}, nil
		}
		if err := encodeNotice(ctx, bin, stem, name, encErr, part); err != nil {
			return nil, err
		}
		skipped = &SkippedPage{Name: name, Err: encErr}
	}
	if err := os.Rename(part, out); err != nil {
		return nil, err
	}
	return skipped, removeSource(src, out)
}

// removeSource deletes the original page once its AVIF is in place.
// When the source already had the output name, the rename replaced it;
// on a case-insensitive volume "001.AVIF" and "001.avif" are one file.
// Either way, deleting src would delete the new page.
func removeSource(src, out string) error {
	if src == out {
		return nil
	}
	si, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if oi, err := os.Stat(out); err == nil && os.SameFile(si, oi) {
		return nil
	}
	return os.Remove(src)
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:k], nil
}

// encodePage writes src as AVIF to dst. avifenc reads JPEG and PNG
// directly; when it rejects one (a CMYK JPEG, say), Go decodes it and
// avifenc gets a clean PNG instead. WebP and GIF always go through Go.
// A decode failure means the bytes are not a readable image; an encode
// failure after a good decode is returned as encodeRejected.
func encodePage(ctx context.Context, bin, src string, format Format, dst string) error {
	var img image.Image
	switch format {
	case JPEG, PNG:
		encErr := runEncoder(ctx, bin, src, dst)
		if encErr == nil || ctx.Err() != nil {
			return encErr
		}
		decoded, err := decodeFile(src, format)
		if err != nil {
			return fmt.Errorf("%v; Go decode: %w", encErr, err)
		}
		img = decoded
	case WebP, GIF:
		decoded, err := decodeFile(src, format)
		if err != nil {
			return err
		}
		img = decoded
	default:
		return errors.New("not a recognised image format")
	}
	err := encodeImage(ctx, bin, img, dst)
	var ioe ioError
	if err == nil || ctx.Err() != nil || errors.As(err, &ioe) {
		return err
	}
	return encodeRejected{err}
}

func decodeFile(path string, format Format) (image.Image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, ioError{err}
	}
	return decodeBytes(b, format)
}

// DecodeStill decodes a JPEG, PNG, WebP or GIF still from its bytes,
// sniffing the format (Sniff) rather than trusting a file name. A GIF
// gives its first frame on the full logical screen; animated WebP and
// any other format are errors.
func DecodeStill(b []byte) (image.Image, error) {
	return decodeBytes(b, Sniff(b))
}

func decodeBytes(b []byte, format Format) (image.Image, error) {
	switch format {
	case JPEG:
		return jpeg.Decode(bytes.NewReader(b))
	case PNG:
		return png.Decode(bytes.NewReader(b))
	case WebP:
		// x/image/webp cannot decode animated WebP; that error leads
		// to a notice page.
		return webp.Decode(bytes.NewReader(b))
	case GIF:
		return gifFirstFrame(b)
	}
	return nil, fmt.Errorf("cannot decode %v", format)
}

// gifFirstFrame draws the first frame onto a canvas the size of the
// logical screen. A frame may be smaller than the screen and offset
// within it, so encoding the frame alone would crop the page.
func gifFirstFrame(b []byte) (image.Image, error) {
	cfg, err := gif.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	frame, err := gif.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	bounds := image.Rect(0, 0, cfg.Width, cfg.Height)
	if bounds.Empty() {
		bounds = frame.Bounds()
	}
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, frame.Bounds(), frame, frame.Bounds().Min, draw.Src)
	return canvas, nil
}

// encodeImage writes img to a temporary PNG outside the chapter folder,
// so an interrupted run never leaves it to be staged, then encodes it.
func encodeImage(ctx context.Context, bin string, img image.Image, dst string) error {
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	return encodeViaTempPNG(ctx, bin, dst, func(w io.Writer) error {
		return enc.Encode(w, img)
	})
}

func encodeViaTempPNG(ctx context.Context, bin, dst string, writePNG func(io.Writer) error) error {
	tmp, err := os.CreateTemp("", "pageformat-*.png")
	if err != nil {
		return ioError{err}
	}
	defer os.Remove(tmp.Name())
	if err := writePNG(tmp); err != nil {
		tmp.Close()
		return ioError{err}
	}
	if err := tmp.Close(); err != nil {
		return ioError{err}
	}
	return runEncoder(ctx, bin, tmp.Name(), dst)
}

// encodeNotice writes a notice page in the slot of a page that could
// not be encoded. Failing here means the encoder itself is broken, so
// the error fails the chapter.
func encodeNotice(ctx context.Context, bin, stem, name string, cause error, dst string) error {
	label := name
	if n, err := strconv.Atoi(stem); err == nil {
		label = strconv.Itoa(n)
	}
	reason := cause.Error()
	if len(reason) > 300 {
		reason = reason[:300]
	}
	lines := []string{
		fmt.Sprintf("Image %s could not be converted", label),
		"The source served bytes that are not a readable image.",
		"file: " + name,
		"reason: " + reason,
	}
	return encodeViaTempPNG(ctx, bin, dst, func(w io.Writer) error {
		return comments.RenderNotice(lines, w)
	})
}
