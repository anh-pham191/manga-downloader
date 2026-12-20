package translate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed swift/ocr.swift swift/render.swift
var swiftSources embed.FS

// ErrNoSwiftc means the helpers need building and the Xcode command-line
// tools are not installed.
var ErrNoSwiftc = errors.New("translate needs swiftc (xcode-select --install)")

// Tools holds the paths of the compiled Swift helpers.
type Tools struct {
	ocr, render string
}

// EnsureTools returns the helpers, compiling them on first use into
// os.UserCacheDir()/downloader/translate/<source hash>/. The folder is
// keyed by the sources, so an edited helper is rebuilt and an unchanged
// one never is.
func EnsureTools(ctx context.Context) (Tools, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return Tools{}, fmt.Errorf("translate tools: %w", err)
	}
	return ensureToolsIn(ctx, filepath.Join(cache, "downloader", "translate"))
}

func ensureToolsIn(ctx context.Context, root string) (Tools, error) {
	dir := filepath.Join(root, sourceHash())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Tools{}, fmt.Errorf("translate tools: %w", err)
	}
	ocr, err := buildTool(ctx, dir, "ocr")
	if err != nil {
		return Tools{}, err
	}
	render, err := buildTool(ctx, dir, "render")
	if err != nil {
		return Tools{}, err
	}
	return Tools{ocr: ocr, render: render}, nil
}

// sourceHash is the first 12 hex digits of the SHA-256 of both helpers.
func sourceHash() string {
	h := sha256.New()
	for _, name := range []string{"ocr", "render"} {
		h.Write(swiftSource(name))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func swiftSource(name string) []byte {
	b, err := swiftSources.ReadFile("swift/" + name + ".swift")
	if err != nil {
		panic(err) // both files are embedded at build time
	}
	return b
}

// buildTool compiles one helper unless its binary is already cached. The
// build happens in a private temp folder and is renamed into place, so
// two processes building at once never see a half-written binary.
func buildTool(ctx context.Context, dir, name string) (string, error) {
	bin := filepath.Join(dir, name)
	if fi, err := os.Stat(bin); err == nil && fi.Mode().IsRegular() {
		return bin, nil
	}
	// Resolved to an absolute path: a process started by launchd has a
	// minimal PATH.
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		return "", ErrNoSwiftc
	}
	tmp, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	defer os.RemoveAll(tmp)
	src := filepath.Join(tmp, name+".swift")
	if err := os.WriteFile(src, swiftSource(name), 0o644); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	part := filepath.Join(tmp, name+".part")
	if _, err := run(ctx, swiftc, "-O", "-o", part, src); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	if err := os.Rename(part, bin); err != nil {
		return "", fmt.Errorf("build %s: %w", name, err)
	}
	return bin, nil
}

// run returns the command's stdout; on failure the error carries its
// stderr, which is where the helpers and swiftc explain themselves.
func run(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// OCR recognises the text on each page with Vision in lang (such as
// SourceLang), in the order given.
func (t Tools) OCR(ctx context.Context, lang string, pages []string) ([]PageLines, error) {
	if len(pages) == 0 {
		return nil, nil
	}
	out, err := run(ctx, t.ocr, append([]string{lang}, pages...)...)
	if err != nil {
		return nil, fmt.Errorf("ocr: %w", err)
	}
	var result []PageLines
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, fmt.Errorf("ocr: reading result: %w", err)
	}
	return result, nil
}

// Letter writes src to dst with each bubble erased and lettered, and
// reports the size each was set at. dst is replaced atomically; its
// extension (.jpg, .jpeg or .png) picks the format.
func (t Tools) Letter(ctx context.Context, src, dst string, bubbles []LetterBubble) ([]Fit, error) {
	page := filepath.Base(src)
	if bubbles == nil {
		bubbles = []LetterBubble{}
	}
	spec, err := os.CreateTemp("", "letter-*.json")
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", page, err)
	}
	defer os.Remove(spec.Name())
	err = json.NewEncoder(spec).Encode(bubbles)
	if cerr := spec.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", page, err)
	}
	out, err := run(ctx, t.render, "letter", src, dst, spec.Name())
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", page, err)
	}
	var fits []Fit
	if err := json.Unmarshal(out, &fits); err != nil {
		return nil, fmt.Errorf("render %s: reading fit report: %w", page, err)
	}
	return fits, nil
}

// Sheet draws a contact sheet of pages into dst, four to a row with each
// file name underneath, for a person to skim before packing.
func (t Tools) Sheet(ctx context.Context, pages []string, dst string) error {
	if _, err := run(ctx, t.render, append([]string{"sheet", dst}, pages...)...); err != nil {
		return fmt.Errorf("sheet %s: %w", filepath.Base(dst), err)
	}
	return nil
}
