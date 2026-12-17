package pageformat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
)

const encoderName = "avifenc"

// encoderArgs is the only place the encoding settings live. Quality 50
// at speed 6 gave pages a quarter to under half their original size
// with no difference a reader could see at 100% on a laptop or phone.
// --ignore-icc drops embedded colour profiles, which add bytes without
// changing how manga pages look. -j 1 keeps each avifenc process on one
// thread, because parallelism comes from encoding many pages at once.
var encoderArgs = []string{"--ignore-icc", "-q", "50", "-s", "6", "-j", "1"}

// fallbackEncoderPaths covers processes started with launchd's minimal
// PATH (/usr/bin:/bin:/usr/sbin:/sbin), such as the MCP server under
// Claude Desktop, where LookPath cannot see a Homebrew install.
var fallbackEncoderPaths = []string{"/opt/homebrew/bin/avifenc", "/usr/local/bin/avifenc"}

// ErrEncoderMissing means avifenc could not be found.
var ErrEncoderMissing = errors.New("avifenc not found; install it with `brew install libavif`")

// encodeSlots bounds avifenc processes across every ConvertDir call in
// the process, so concurrent chapters share the CPUs instead of each
// starting NumCPU encoders of its own.
var encodeSlots = make(chan struct{}, runtime.NumCPU())

var (
	encoderMu   sync.Mutex
	encoderPath string // cached once found; a miss is retried next call
)

// CheckEncoder reports whether avifenc can be found, so a caller can
// fail once before starting work rather than once per chapter.
func CheckEncoder() error {
	_, err := encoder()
	return err
}

func encoder() (string, error) {
	encoderMu.Lock()
	defer encoderMu.Unlock()
	if encoderPath != "" {
		return encoderPath, nil
	}
	p, err := resolveEncoder(fallbackEncoderPaths)
	if err != nil {
		return "", err
	}
	encoderPath = p
	return p, nil
}

// resolveEncoder returns an absolute avifenc path: PATH first, then the
// usual Homebrew locations.
func resolveEncoder(fallbacks []string) (string, error) {
	if p, err := exec.LookPath(encoderName); err == nil {
		return p, nil
	}
	for _, p := range fallbacks {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", ErrEncoderMissing
}

func acquireSlot(ctx context.Context) error {
	select {
	case encodeSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func releaseSlot() { <-encodeSlots }

// runEncoder encodes src (JPEG or PNG; avifenc sniffs the bytes, not
// the name) into dst, then checks that dst is an AVIF of src's size,
// because avifenc can exit 0 without writing a usable file. Cancelling
// ctx kills the process.
func runEncoder(ctx context.Context, bin, src, dst string) error {
	args := append(append([]string{}, encoderArgs...), src, dst)
	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err == nil {
		return verifyOutput(src, dst)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("avifenc: %w: %s", err, lastLine(out))
}

// lastLine keeps avifenc's final message, which names the failure,
// without its verbose progress output.
func lastLine(out []byte) string {
	out = bytes.TrimSpace(out)
	if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return string(out)
}
